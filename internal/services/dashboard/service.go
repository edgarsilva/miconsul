package dashboard

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"time"

	"miconsul/internal/lib/cache"
	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"
	"miconsul/internal/server"
	view "miconsul/internal/views"

	"github.com/gofiber/fiber/v3"
	"github.com/skudra-go/ant"
)

const statsCacheTTL = 5 * time.Minute

type service struct {
	*server.Server
}

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("dashboard service requires a non-nil server")
	}

	return service{
		Server: s,
	}, nil
}

func (s service) FavoriteClinic(c fiber.Ctx, userID uint) (models.Clinic, error) {
	cl := models.Clinics
	clinics, err := s.DB.Clinics.
		Where(ant.Eq(&cl.UserID, userID)).
		OrderByDesc(&cl.Favorite).
		ThenBy(&cl.CreatedAt).
		Limit(1).
		All(c.Context())
	if err != nil {
		return models.Clinic{}, fmt.Errorf("find favorite clinic: %w", err)
	}

	if len(clinics) == 0 {
		return models.Clinic{}, nil
	}

	return *clinics[0], nil
}

// FindAppointmentsBy returns up to 10 of the user's appointments booked
// in timeframe, newest first, filtered by statuses when there are any.
func (s service) FindAppointmentsBy(ctx context.Context, userID uint, timeframe libtime.Timeframe, statuses []models.AppointmentStatus) ([]models.Appointment, error) {
	a := models.Appointments
	rows, err := s.DB.Appointments.
		Where(ant.Eq(&a.UserID, userID)).
		Scope(a.BookedIn(timeframe), a.WithStatus(statuses...), a.WithPatientAndClinic()).
		OrderByDesc(&a.BookedAt).
		Limit(10).
		All(ctx)
	if err != nil {
		return []models.Appointment{}, fmt.Errorf("find dashboard appointments: %w", err)
	}

	appointments := make([]models.Appointment, 0, len(rows))
	for _, row := range rows {
		appointments = append(appointments, *row)
	}

	return appointments, nil
}

// FindFeedEventsByUserID returns the user's newest appointment feed events,
// at most limit, however old they are.
func (s service) FindFeedEventsByUserID(ctx context.Context, userID uint, limit int) ([]models.FeedEvent, error) {
	a := models.Appointments
	f := models.FeedEvents
	appointmentUIDs := ant.SubOf(s.DB.Appointments.WithDeleted().Where(ant.Eq(&a.UserID, userID)), &a.UID)

	rows, err := s.DB.FeedEvents.
		Where(ant.Eq(&f.FeedEventableType, a.FeedEventableType()), ant.InSub(&f.FeedEventableID, appointmentUIDs)).
		OrderByDesc(&f.OcurredAt).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find feed events: %w", err)
	}

	events := make([]models.FeedEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, *row)
	}

	return events, nil
}

// CalcDashboardStats returns the user's patient and appointment stats, cached
// for 5 minutes. Stats are only cached when every count succeeds. A cache that
// fails is logged and the stats are counted.
func (s service) CalcDashboardStats(ctx context.Context, cu models.User) (view.DashboardStats, error) {
	ctx, span := s.Trace(ctx, "dashboard/services.CalcDashboardStats")
	defer span.End()

	cacheKey := statsCacheKey(cu.ID)
	if stats, ok := s.readCachedStats(ctx, cacheKey); ok {
		return stats, nil
	}

	patStats, err := s.CalcPatientStats(ctx, cu)
	if err != nil {
		return view.DashboardStats{}, fmt.Errorf("count patients: %w", err)
	}

	apptStats, err := s.CalcAppointmentStats(ctx, cu)
	if err != nil {
		return view.DashboardStats{}, fmt.Errorf("count appointments: %w", err)
	}

	revenue, err := s.CalcMonthRevenue(ctx, cu, time.Now())
	if err != nil {
		return view.DashboardStats{}, fmt.Errorf("sum revenue: %w", err)
	}

	stats := view.DashboardStats{
		Patients:     patStats,
		Appointments: apptStats,
		Revenue:      revenue,
	}

	s.LogError(ctx, "cache_write_user_stats", s.writeCachedStats(ctx, cacheKey, stats))

	return stats, nil
}

// CalcPatientStats returns how many patients the user has and how many were
// added this month.
func (s service) CalcPatientStats(ctx context.Context, cu models.User) (view.DashboardStat, error) {
	ctx, span := s.Trace(ctx, "dashboard/services:CalcPatientStats")
	defer span.End()

	p := models.Patients
	patients := s.DB.Patients.Where(ant.Eq(&p.UserID, cu.ID))

	return monthlyStat(ctx, patients, ant.Lt(&p.CreatedAt, startOfMonthUTC()))
}

// CalcAppointmentStats returns how many appointments the user has and how many
// were added this month.
func (s service) CalcAppointmentStats(ctx context.Context, cu models.User) (view.DashboardStat, error) {
	ctx, span := s.Trace(ctx, "dashboard/services:CalcAppointmentStats")
	defer span.End()

	a := models.Appointments
	appointments := s.DB.Appointments.Where(ant.Eq(&a.UserID, cu.ID))

	return monthlyStat(ctx, appointments, ant.Lt(&a.CreatedAt, startOfMonthUTC()))
}

// CalcMonthRevenue sums the price of the user's done appointments booked this
// month up to now, and over the same span of last month, in the clinic
// timezone. Last month's span stops at its end when it is shorter.
func (s service) CalcMonthRevenue(ctx context.Context, cu models.User, now time.Time) (view.DashboardRevenue, error) {
	ctx, span := s.Trace(ctx, "dashboard/services:CalcMonthRevenue")
	defer span.End()

	monthStart, _ := libtime.TimeframeBounds(now, models.DefaultTimezone, libtime.TimeframeMonth)
	elapsed := now.Sub(monthStart)
	prevStart := monthStart.AddDate(0, -1, 0)
	prevEnd := prevStart.Add(elapsed)
	if prevEnd.After(monthStart) {
		prevEnd = monthStart
	}

	a := models.Appointments
	done := s.DB.Appointments.Where(
		ant.Eq(&a.UserID, cu.ID),
		ant.Eq(&a.Status, models.AppointmentDone),
	)

	total, err := sumRevenue(ctx, done, monthStart, now)
	if err != nil {
		return view.DashboardRevenue{}, fmt.Errorf("sum this month: %w", err)
	}

	previous, err := sumRevenue(ctx, done, prevStart, prevEnd)
	if err != nil {
		return view.DashboardRevenue{}, fmt.Errorf("sum last month: %w", err)
	}

	return view.DashboardRevenue{Total: total, Previous: previous}, nil
}

// monthlyStat counts the rows of base and how many of them were created before
// the start of the month, and returns the total with the difference.
func monthlyStat[T any](ctx context.Context, base *ant.Query[T], beforeMonth ant.Cond) (view.DashboardStat, error) {
	total, err := base.Count(ctx)
	if err != nil {
		return view.DashboardStat{}, fmt.Errorf("count rows: %w", err)
	}

	lastMonth, err := base.Where(beforeMonth).Count(ctx)
	if err != nil {
		return view.DashboardStat{}, fmt.Errorf("count rows before this month: %w", err)
	}

	return view.DashboardStat{
		Total: int(total),
		Diff:  int(total - lastMonth),
	}, nil
}

// startOfMonthUTC returns the start of the current month in the clinic
// timezone, in UTC.
func startOfMonthUTC() time.Time {
	return libtime.BoM(libtime.InTimezone(time.Now(), models.DefaultTimezone)).UTC()
}

// sumRevenue sums the price of the done appointments in base booked in
// [start, end), in cents.
func sumRevenue(ctx context.Context, done *ant.Query[models.Appointment], start, end time.Time) (int, error) {
	a := models.Appointments
	booked := done.Where(ant.Gte(&a.BookedAt, start.UTC()), ant.Lt(&a.BookedAt, end.UTC()))

	total, err := ant.SumOf(ctx, booked, &a.Price)
	if err != nil {
		return 0, fmt.Errorf("sum prices: %w", err)
	}

	return total, nil
}

// readCachedStats returns the stats cached under key, and false when there are
// none or the cache fails. A failure other than a miss is logged.
func (s service) readCachedStats(ctx context.Context, key string) (view.DashboardStats, bool) {
	data, err := s.Cache.Get(ctx, key)
	if errors.Is(err, cache.ErrMiss) {
		return view.DashboardStats{}, false
	}
	if err != nil {
		s.LogError(ctx, "cache_read_user_stats", err)
		return view.DashboardStats{}, false
	}

	var stats view.DashboardStats
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&stats); err != nil {
		s.LogError(ctx, "cache_read_user_stats", fmt.Errorf("decode dashboard stats: %w", err))
		return view.DashboardStats{}, false
	}

	return stats, true
}

// writeCachedStats caches stats under key for statsCacheTTL.
func (s service) writeCachedStats(ctx context.Context, key string, stats view.DashboardStats) error {
	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(stats); err != nil {
		return fmt.Errorf("encode dashboard stats: %w", err)
	}

	return s.Cache.Set(ctx, key, buffer.Bytes(), statsCacheTTL)
}

// statsCacheKey is the cache key of the dashboard stats of the user with userID.
func statsCacheKey(userID uint) string {
	return fmt.Sprintf("user:%d:dashboard_stats", userID)
}
