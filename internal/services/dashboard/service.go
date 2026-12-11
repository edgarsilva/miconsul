package dashboard

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"slices"
	"time"

	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"
	"miconsul/internal/server"
	view "miconsul/internal/views"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"github.com/skudra-go/ant"
)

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
	cl := ant.Fields[models.Clinic]()
	clinics, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&cl.UserID, userID), ant.IsNull(&cl.DeletedAt)).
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
// in timeframe, filtered by statuses when there are any.
func (s service) FindAppointmentsBy(ctx context.Context, userID uint, timeframe libtime.Timeframe, statuses []models.AppointmentStatus) ([]models.Appointment, error) {
	a := ant.Fields[models.Appointment]()
	bookedIn := models.AppointmentBookedIn(timeframe)
	withStatus := models.AppointmentWithStatus(statuses...)

	rows, err := s.DB.Ant.Appointments.
		Where(ant.Eq(&a.UserID, userID), ant.IsNull(&a.DeletedAt)).
		Scope(bookedIn, withStatus).
		Limit(10).
		All(ctx)
	if err != nil {
		return []models.Appointment{}, fmt.Errorf("find dashboard appointments: %w", err)
	}

	appointments := make([]models.Appointment, 0, len(rows))
	for _, row := range rows {
		appointments = append(appointments, *row)
	}

	if err := s.findAppointmentRelations(ctx, appointments); err != nil {
		return appointments, fmt.Errorf("load dashboard appointment relations: %w", err)
	}

	return appointments, nil
}

// FindFeedEventsByUserID returns the user's newest appointment feed events,
// at most limit, however old they are.
func (s service) FindFeedEventsByUserID(ctx context.Context, userID uint, limit int) ([]models.FeedEvent, error) {
	a := ant.Fields[models.Appointment]()
	f := ant.Fields[models.FeedEvent]()
	appointmentUIDs := ant.SubOf(s.DB.Ant.Appointments.Where(ant.Eq(&a.UserID, userID)), &a.UID)

	rows, err := s.DB.Ant.FeedEvents.
		Where(ant.Eq(&f.FeedEventableType, "appointments"), ant.InSub(&f.FeedEventableID, appointmentUIDs)).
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
// for 15 minutes. Stats are only cached when every count succeeds.
func (s service) CalcDashboardStats(ctx context.Context, cu models.User) (view.DashboardStats, error) {
	ctx, span := s.Trace(ctx, "dashboard/services.CalcDashboardStats")
	defer span.End()

	cacheKey := cu.UID + ".dashboard.stats"
	if stats, ok := s.ReadStatsCache(cacheKey); ok {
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

	if err := s.WriteStatsCache(cacheKey, stats); err != nil {
		log.Warn("cache dashboard stats:", err)
	}

	return stats, nil
}

func (s service) WriteStatsCache(cachekey string, stats view.DashboardStats) error {
	statsBytes, err := Serialize(stats)
	if err != nil {
		return err
	}

	err = s.CacheWrite(cachekey, &statsBytes, 15*time.Minute)
	if err != nil {
		return err
	}

	return nil
}

func (s service) ReadStatsCache(cachekey string) (stats view.DashboardStats, ok bool) {
	cacheBytes := make([]byte, 32)
	err := s.CacheRead(cachekey, &cacheBytes)
	if err != nil {
		return stats, false
	}

	stats, err = Deserialize(cacheBytes)
	if err != nil {
		return stats, false
	}

	return stats, true
}

// CalcPatientStats returns how many patients the user has and how many were
// added this month.
func (s service) CalcPatientStats(ctx context.Context, cu models.User) (view.DashboardStat, error) {
	ctx, span := s.Trace(ctx, "dashboard/services:CalcPatientStats")
	defer span.End()

	p := ant.Fields[models.Patient]()
	patients := s.DB.Ant.Patients.Where(ant.Eq(&p.UserID, cu.ID), ant.IsNull(&p.DeletedAt))

	return monthlyStat(ctx, patients, ant.Lt(&p.CreatedAt, startOfMonthUTC()))
}

// CalcAppointmentStats returns how many appointments the user has and how many
// were added this month.
func (s service) CalcAppointmentStats(ctx context.Context, cu models.User) (view.DashboardStat, error) {
	ctx, span := s.Trace(ctx, "dashboard/services:CalcAppointmentStats")
	defer span.End()

	a := ant.Fields[models.Appointment]()
	appointments := s.DB.Ant.Appointments.Where(ant.Eq(&a.UserID, cu.ID), ant.IsNull(&a.DeletedAt))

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

	a := ant.Fields[models.Appointment]()
	done := s.DB.Ant.Appointments.Where(
		ant.Eq(&a.UserID, cu.ID),
		ant.Eq(&a.Status, models.AppointmentDone),
		ant.IsNull(&a.DeletedAt),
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

func Serialize(stats view.DashboardStats) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := gob.NewEncoder(&buffer)

	err := encoder.Encode(stats)
	if err != nil {
		return []byte{}, err
	}

	return buffer.Bytes(), nil
}

func Deserialize(statsB []byte) (view.DashboardStats, error) {
	buffer := bytes.NewBuffer(statsB)
	decoder := gob.NewDecoder(buffer)

	var stats view.DashboardStats
	err := decoder.Decode(&stats)
	if err != nil {
		fmt.Println("Error deserializing:", err)
		return view.DashboardStats{}, err
	}

	return stats, err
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
	a := ant.Fields[models.Appointment]()
	booked := done.Where(ant.Gte(&a.BookedAt, start.UTC()), ant.Lt(&a.BookedAt, end.UTC()))

	total, err := ant.SumOf(ctx, booked, &a.Price)
	if err != nil {
		return 0, fmt.Errorf("sum prices: %w", err)
	}

	return total, nil
}

// findAppointmentRelations sets the patient and clinic of each appointment.
// A patient or clinic that was deleted leaves its zero value.
func (s service) findAppointmentRelations(ctx context.Context, appointments []models.Appointment) error {
	if len(appointments) == 0 {
		return nil
	}

	patientIDs := make([]uint, 0, len(appointments))
	clinicIDs := make([]uint, 0, len(appointments))
	for _, appointment := range appointments {
		patientIDs = append(patientIDs, appointment.PatientID)
		clinicIDs = append(clinicIDs, appointment.ClinicID)
	}
	slices.Sort(patientIDs)
	slices.Sort(clinicIDs)
	patientIDs = slices.Compact(patientIDs)
	clinicIDs = slices.Compact(clinicIDs)

	p := ant.Fields[models.Patient]()
	patients, err := s.DB.Ant.Patients.Where(ant.In(&p.ID, patientIDs...), ant.IsNull(&p.DeletedAt)).All(ctx)
	if err != nil {
		return fmt.Errorf("find patients: %w", err)
	}

	cl := ant.Fields[models.Clinic]()
	clinics, err := s.DB.Ant.Clinics.Where(ant.In(&cl.ID, clinicIDs...), ant.IsNull(&cl.DeletedAt)).All(ctx)
	if err != nil {
		return fmt.Errorf("find clinics: %w", err)
	}

	patientsByID := make(map[uint]models.Patient, len(patients))
	for _, patient := range patients {
		patientsByID[patient.ID] = *patient
	}
	clinicsByID := make(map[uint]models.Clinic, len(clinics))
	for _, clinic := range clinics {
		clinicsByID[clinic.ID] = *clinic
	}

	for i := range appointments {
		appointments[i].Patient = patientsByID[appointments[i].PatientID]
		appointments[i].Clinic = clinicsByID[appointments[i].ClinicID]
	}

	return nil
}
