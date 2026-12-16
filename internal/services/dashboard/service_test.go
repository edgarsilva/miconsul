package dashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"
	"miconsul/internal/server"
	view "miconsul/internal/views"

	"github.com/gofiber/fiber/v3"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestSerializeDeserializeRoundTrip(t *testing.T) {
	original := view.DashboardStats{
		Patients:     view.DashboardStat{Total: 10, Diff: 2},
		Appointments: view.DashboardStat{Total: 7, Diff: -1},
		Revenue:      view.DashboardRevenue{Total: 150050, Previous: 140000},
	}

	encoded, err := Serialize(original)
	if err != nil {
		t.Fatalf("serialize failed: %v", err)
	}
	if len(encoded) == 0 {
		t.Fatalf("expected non-empty serialized bytes")
	}

	decoded, err := Deserialize(encoded)
	if err != nil {
		t.Fatalf("deserialize failed: %v", err)
	}

	if decoded != original {
		t.Fatalf("expected round-trip stats %#v, got %#v", original, decoded)
	}
}

func TestDeserializeInvalidBytes(t *testing.T) {
	_, err := Deserialize([]byte("not-gob-data"))
	if err == nil {
		t.Fatalf("expected invalid gob bytes to fail deserialization")
	}
}

func TestNewServiceRequiresServer(t *testing.T) {
	_, err := NewService(nil)
	if err == nil {
		t.Fatalf("expected nil server to return an error")
	}
}

func TestNewServiceSuccess(t *testing.T) {
	svc, err := NewService(&server.Server{})
	if err != nil {
		t.Fatalf("expected NewService success, got %v", err)
	}
	if svc.Server == nil {
		t.Fatalf("expected service to hold server reference")
	}
}

func TestStatsCacheHelpers(t *testing.T) {
	stats := view.DashboardStats{
		Patients:     view.DashboardStat{Total: 3, Diff: 1},
		Appointments: view.DashboardStat{Total: 8, Diff: -2},
	}

	t.Run("write succeeds when cache is nil", func(t *testing.T) {
		svc := service{Server: &server.Server{}}
		if err := svc.WriteStatsCache("dashboard.stats", stats); err != nil {
			t.Fatalf("expected nil-cache write to be no-op success, got %v", err)
		}
	})

	t.Run("read returns false when cache misses", func(t *testing.T) {
		svc := service{Server: &server.Server{}}
		_, ok := svc.ReadStatsCache("dashboard.stats")
		if ok {
			t.Fatalf("expected cache miss to return ok=false")
		}
	})

	t.Run("read returns true when cache has serialized stats", func(t *testing.T) {
		encoded, err := Serialize(stats)
		if err != nil {
			t.Fatalf("serialize failed: %v", err)
		}

		cache := &inMemoryCache{data: map[string][]byte{"dashboard.stats": encoded}}
		svc := service{Server: &server.Server{Cache: cache}}

		got, ok := svc.ReadStatsCache("dashboard.stats")
		if !ok {
			t.Fatalf("expected cache hit")
		}
		if got != stats {
			t.Fatalf("expected cached stats %#v, got %#v", stats, got)
		}
	})
}

type inMemoryCache struct {
	data map[string][]byte
}

func (c *inMemoryCache) Read(key string, dst *[]byte) error {
	b, ok := c.data[key]
	if !ok {
		return errors.New("cache miss")
	}
	*dst = append((*dst)[:0], b...)
	return nil
}

func (c *inMemoryCache) Write(key string, src *[]byte, ttl time.Duration) error {
	_ = ttl
	if c.data == nil {
		c.data = map[string][]byte{}
	}
	b := append([]byte(nil), (*src)...)
	c.data[key] = b
	return nil
}

func TestCalcDashboardStats(t *testing.T) {
	t.Run("caches stats when every count succeeds", func(t *testing.T) {
		svc, cache := newStatsServiceForTests(t)
		user := models.User{ID: 1, UID: "user_1"}

		if _, err := svc.CalcDashboardStats(context.Background(), user); err != nil {
			t.Fatalf("CalcDashboardStats: %v", err)
		}
		if _, ok := cache.data[user.UID+".dashboard.stats"]; !ok {
			t.Fatalf("expected the stats to be cached")
		}
	})

	t.Run("returns the error and doesn't cache when a count fails", func(t *testing.T) {
		svc, cache := newStatsServiceForTests(t)
		user := models.User{ID: 1, UID: "user_1"}
		execSQL(t, svc.DB, "DROP TABLE patients")

		if _, err := svc.CalcDashboardStats(context.Background(), user); err == nil {
			t.Fatalf("expected the count error")
		}
		if _, ok := cache.data[user.UID+".dashboard.stats"]; ok {
			t.Fatalf("expected no cached stats after a failed count")
		}
	})
}

func TestFindFeedEventsByUserID(t *testing.T) {
	svc, _ := newStatsServiceForTests(t)
	now := time.Now().UTC()

	mine := models.Appointment{UserID: 1, ClinicID: 1, PatientID: 1, BookedAt: now, Token: "tok_feed_mine"}
	theirs := models.Appointment{UserID: 2, ClinicID: 1, PatientID: 1, BookedAt: now, Token: "tok_feed_theirs"}
	for _, apnt := range []*models.Appointment{&mine, &theirs} {
		dbtest.Insert(t, &svc.DB.Appointments, apnt)
	}

	newEvent := func(apnt models.Appointment, ocurredAt time.Time) *models.FeedEvent {
		return &models.FeedEvent{
			Name:              "updated",
			SubjectID:         "user_1",
			SubjectType:       "users",
			Target:            "Appointment",
			TargetID:          apnt.UID,
			FeedEventableID:   apnt.UID,
			FeedEventableType: "appointments",
			OcurredAt:         ocurredAt,
		}
	}
	events := []*models.FeedEvent{newEvent(theirs, now)}
	for day := range 14 {
		events = append(events, newEvent(mine, now.AddDate(0, 0, -day)))
	}
	for _, event := range events {
		dbtest.Insert(t, &svc.DB.FeedEvents, event)
	}

	got, err := svc.FindFeedEventsByUserID(t.Context(), 1, 10)
	if err != nil {
		t.Fatalf("FindFeedEventsByUserID: %v", err)
	}

	if len(got) != 10 {
		t.Fatalf("got %d events, want 10", len(got))
	}
	for i, event := range got {
		if event.FeedEventableID != mine.UID {
			t.Errorf("event %d belongs to another user's appointment", i)
		}
		if i > 0 && event.OcurredAt.After(got[i-1].OcurredAt) {
			t.Errorf("event %d is newer than event %d, want newest first", i, i-1)
		}
	}
	if oldest := got[len(got)-1].OcurredAt; now.Sub(oldest) < 8*24*time.Hour {
		t.Errorf("oldest event is %s old, want events older than 3 days to still show", now.Sub(oldest))
	}
}

func TestFindFeedEventsByUserIDKeepsEventsOfDeletedAppointments(t *testing.T) {
	svc, _ := newStatsServiceForTests(t)

	removed := models.Appointment{UserID: 1, ClinicID: 1, PatientID: 1, BookedAt: time.Now(), Token: "tok_feed_removed"}
	dbtest.Insert(t, &svc.DB.Appointments, &removed)
	dbtest.Insert(t, &svc.DB.FeedEvents, &models.FeedEvent{
		Name:              "deleted",
		SubjectID:         "user_1",
		SubjectType:       "users",
		Target:            "Appointment",
		TargetID:          removed.UID,
		FeedEventableID:   removed.UID,
		FeedEventableType: "appointments",
		OcurredAt:         time.Now(),
	})
	execSQL(t, svc.DB, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", removed.ID)

	got, err := svc.FindFeedEventsByUserID(t.Context(), 1, 10)
	if err != nil || len(got) != 1 || got[0].FeedEventableID != removed.UID {
		t.Fatalf("events = %+v, %v, want the deleted appointment's event", got, err)
	}
}

// newStatsServiceForTests returns a dashboard service with a migrated
// database and an in-memory cache.
func newStatsServiceForTests(t *testing.T) (service, *inMemoryCache) {
	t.Helper()

	cache := &inMemoryCache{}
	svc := service{Server: &server.Server{
		DB:             dbtest.New(t),
		Cache:          cache,
		TracerProvider: noop.NewTracerProvider(),
	}}

	return svc, cache
}

func TestCalcMonthRevenue(t *testing.T) {
	svc, _ := newStatsServiceForTests(t)
	user := models.User{ID: 1, UID: "user_1"}

	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	now := time.Date(2026, time.March, 31, 10, 0, 0, 0, mx)

	bookings := []struct {
		name     string
		userID   uint
		bookedAt time.Time
		status   models.AppointmentStatus
		price    int
	}{
		{"early in month", 1, time.Date(2026, time.March, 2, 9, 0, 0, 0, mx), models.AppointmentDone, 100000},
		{"morning today", 1, time.Date(2026, time.March, 31, 9, 0, 0, 0, mx), models.AppointmentDone, 50050},
		{"later today", 1, time.Date(2026, time.March, 31, 12, 0, 0, 0, mx), models.AppointmentDone, 70000},
		{"canceled", 1, time.Date(2026, time.March, 10, 9, 0, 0, 0, mx), models.AppointmentCanceled, 99900},
		{"not done", 1, time.Date(2026, time.March, 11, 9, 0, 0, 0, mx), models.AppointmentPending, 99900},
		{"other user", 2, time.Date(2026, time.March, 12, 9, 0, 0, 0, mx), models.AppointmentDone, 99900},
		{"mid last month", 1, time.Date(2026, time.February, 10, 9, 0, 0, 0, mx), models.AppointmentDone, 120000},
		{"March in UTC", 1, time.Date(2026, time.February, 28, 20, 0, 0, 0, mx), models.AppointmentDone, 20000},
		{"two months ago", 1, time.Date(2026, time.January, 31, 9, 0, 0, 0, mx), models.AppointmentDone, 99900},
	}
	for i, b := range bookings {
		apnt := models.Appointment{
			UserID:    b.userID,
			ClinicID:  1,
			PatientID: 1,
			BookedAt:  b.bookedAt,
			Status:    b.status,
			Price:     b.price,
			Token:     fmt.Sprintf("tok_revenue_%d", i),
		}
		dbtest.Insert(t, &svc.DB.Appointments, &apnt)
	}

	hidden := models.Appointment{UserID: 1, ClinicID: 1, PatientID: 1, BookedAt: time.Date(2026, time.March, 15, 9, 0, 0, 0, mx), Status: models.AppointmentDone, Price: 77700, Token: "tok_revenue_deleted"}
	dbtest.Insert(t, &svc.DB.Appointments, &hidden)
	execSQL(t, svc.DB, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", hidden.ID)

	got, err := svc.CalcMonthRevenue(t.Context(), user, now)
	if err != nil {
		t.Fatalf("CalcMonthRevenue: %v", err)
	}

	want := view.DashboardRevenue{Total: 150050, Previous: 140000}
	if got != want {
		t.Fatalf("revenue = %+v, want %+v", got, want)
	}
}

func TestFavoriteClinic(t *testing.T) {
	svc, _ := newStatsServiceForTests(t)

	create := func(clinic models.Clinic) models.Clinic {
		t.Helper()
		dbtest.Insert(t, &svc.DB.Clinics, &clinic)
		return clinic
	}
	create(models.Clinic{UserID: 1, Name: "Older"})
	create(models.Clinic{UserID: 1, Name: "Newer"})
	create(models.Clinic{UserID: 2, Name: "Other user's favorite", Favorite: true})
	removed := create(models.Clinic{UserID: 1, Name: "Deleted favorite", Favorite: true})
	execSQL(t, svc.DB, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", removed.ID)

	var (
		asUser uint
		got    models.Clinic
	)
	app := fiber.New()
	app.Get("/clinic", func(c fiber.Ctx) error {
		var err error
		got, err = svc.FavoriteClinic(c, asUser)
		if err != nil {
			return err
		}

		return c.SendStatus(http.StatusOK)
	})
	favorite := func(userID uint) models.Clinic {
		t.Helper()

		asUser = userID
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/clinic", nil))
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("FavoriteClinic: response %v, err %v", resp, err)
		}

		return got
	}

	if got := favorite(1); got.Name != "Older" {
		t.Fatalf("without a live favorite got %q, want the oldest clinic %q", got.Name, "Older")
	}

	live := create(models.Clinic{UserID: 1, Name: "Live favorite", Favorite: true})
	if got := favorite(1); got.ID != live.ID {
		t.Fatalf("got %q, want the live favorite %q", got.Name, live.Name)
	}
	if got := favorite(3); got.ID != 0 {
		t.Fatalf("user without clinics got %q, want the zero clinic", got.Name)
	}
}

func TestFindAppointmentsBy(t *testing.T) {
	svc, _ := newStatsServiceForTests(t)
	clinic := models.Clinic{UserID: 1, Name: "North"}
	gone := models.Clinic{UserID: 1, Name: "Closed"}
	for _, c := range []*models.Clinic{&clinic, &gone} {
		dbtest.Insert(t, &svc.DB.Clinics, c)
	}
	alma := models.Patient{UserID: 1, Name: "Alma", Age: 30, Phone: "555", Email: "alma@example.com"}
	bruno := models.Patient{UserID: 1, Name: "Bruno", Age: 40, Phone: "556", Email: "bruno@example.com"}
	for _, p := range []*models.Patient{&alma, &bruno} {
		dbtest.Insert(t, &svc.DB.Patients, p)
	}
	execSQL(t, svc.DB, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", bruno.ID)
	execSQL(t, svc.DB, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", gone.ID)

	create := func(token string, userID uint, c models.Clinic, p models.Patient, bookedAt time.Time, status models.AppointmentStatus) models.Appointment {
		t.Helper()
		apnt := models.Appointment{UserID: userID, ClinicID: c.ID, PatientID: p.ID, BookedAt: bookedAt, Status: status, Token: token}
		dbtest.Insert(t, &svc.DB.Appointments, &apnt)
		return apnt
	}
	confirmed := create("tok_confirmed", 1, clinic, alma, time.Now(), models.AppointmentConfirmed)
	create("tok_pending", 1, clinic, alma, time.Now(), models.AppointmentPending)
	deletedPatient := create("tok_deleted_patient", 1, clinic, bruno, time.Now(), models.AppointmentConfirmed)
	deletedClinic := create("tok_deleted_clinic", 1, gone, alma, time.Now(), models.AppointmentConfirmed)
	create("tok_other_user", 2, clinic, alma, time.Now(), models.AppointmentConfirmed)
	create("tok_next_month", 1, clinic, alma, time.Now().AddDate(0, 2, 0), models.AppointmentConfirmed)
	removed := create("tok_removed", 1, clinic, alma, time.Now(), models.AppointmentConfirmed)
	execSQL(t, svc.DB, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", removed.ID)

	byID := func(got []models.Appointment) map[uint]models.Appointment {
		m := map[uint]models.Appointment{}
		for _, apnt := range got {
			m[apnt.ID] = apnt
		}
		return m
	}

	got, err := svc.FindAppointmentsBy(t.Context(), 1, libtime.TimeframeMonth, nil)
	if err != nil {
		t.Fatalf("FindAppointmentsBy: %v", err)
	}
	rows := byID(got)
	if len(got) != 4 {
		t.Fatalf("got %d appointments, want the user's 4 live ones booked this month", len(got))
	}
	if _, ok := rows[removed.ID]; ok {
		t.Errorf("a deleted appointment is listed")
	}
	if row := rows[confirmed.ID]; row.Patient.Name != "Alma" || row.Clinic.Name != "North" {
		t.Errorf("patient %q and clinic %q, want Alma and North", row.Patient.Name, row.Clinic.Name)
	}
	if row := rows[deletedPatient.ID]; row.Patient.Name != "Bruno" || row.Clinic.Name != "North" {
		t.Errorf("patient %q and clinic %q, want the deleted Bruno and North", row.Patient.Name, row.Clinic.Name)
	}
	if row := rows[deletedClinic.ID]; row.Clinic.Name != "Closed" || row.Patient.Name != "Alma" {
		t.Errorf("clinic %q and patient %q, want the deleted Closed and Alma", row.Clinic.Name, row.Patient.Name)
	}

	got, err = svc.FindAppointmentsBy(t.Context(), 1, libtime.TimeframeMonth, []models.AppointmentStatus{models.AppointmentPending})
	if err != nil {
		t.Fatalf("FindAppointmentsBy pending: %v", err)
	}
	if len(got) != 1 || got[0].Status != models.AppointmentPending {
		t.Fatalf("got %+v, want only the pending appointment", got)
	}

	got, err = svc.FindAppointmentsBy(t.Context(), 9, libtime.TimeframeMonth, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("user without appointments got %d, %v", len(got), err)
	}
}

func TestCalcPatientAndAppointmentStats(t *testing.T) {
	svc, _ := newStatsServiceForTests(t)
	user := models.User{ID: 1, UID: "user_1"}
	lastMonth := time.Now().AddDate(0, -2, 0)

	create := func(userID uint, name string, createdAt time.Time) models.Patient {
		t.Helper()
		patient := models.Patient{UserID: userID, Name: name, Age: 30, Phone: "555", Email: name + "@example.com",
			CreatedAt: createdAt}
		dbtest.Insert(t, &svc.DB.Patients, &patient)
		return patient
	}
	create(1, "old", lastMonth)
	create(1, "older", lastMonth)
	create(1, "recent", time.Now())
	create(2, "other", time.Now())
	removed := create(1, "removed", time.Now())
	execSQL(t, svc.DB, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", removed.ID)

	got, err := svc.CalcPatientStats(t.Context(), user)
	if err != nil {
		t.Fatalf("CalcPatientStats: %v", err)
	}
	if want := (view.DashboardStat{Total: 3, Diff: 1}); got != want {
		t.Fatalf("patient stats = %+v, want %+v", got, want)
	}

	createAppointment := func(userID uint, token string, createdAt time.Time) models.Appointment {
		t.Helper()
		apnt := models.Appointment{UserID: userID, ClinicID: 1, PatientID: 1, BookedAt: time.Now(), Token: token,
			CreatedAt: createdAt}
		dbtest.Insert(t, &svc.DB.Appointments, &apnt)
		return apnt
	}
	createAppointment(1, "tok_stat_old", lastMonth)
	createAppointment(1, "tok_stat_older", lastMonth)
	createAppointment(1, "tok_stat_recent", time.Now())
	createAppointment(2, "tok_stat_other", time.Now())
	gone := createAppointment(1, "tok_stat_removed", lastMonth)
	execSQL(t, svc.DB, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", gone.ID)

	gotAppointments, err := svc.CalcAppointmentStats(t.Context(), user)
	if err != nil {
		t.Fatalf("CalcAppointmentStats: %v", err)
	}
	if want := (view.DashboardStat{Total: 3, Diff: 1}); gotAppointments != want {
		t.Fatalf("appointment stats = %+v, want %+v", gotAppointments, want)
	}
}

func execSQL(t *testing.T, db *database.Database, query string, args ...any) {
	t.Helper()

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if _, err := sqlDB.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func TestFindAppointmentsByReturnsTheNewestTen(t *testing.T) {
	svc, _ := newStatsServiceForTests(t)
	clinic := models.Clinic{UserID: 1, Name: "North"}
	dbtest.Insert(t, &svc.DB.Clinics, &clinic)
	patient := models.Patient{UserID: 1, Name: "Alma", Age: 30, Phone: "555", Email: "alma@example.com"}
	dbtest.Insert(t, &svc.DB.Patients, &patient)

	now := time.Now().UTC()
	monthMiddle := time.Date(now.Year(), now.Month(), 15, 12, 0, 0, 0, time.UTC)
	for _, hour := range []int{3, 11, 0, 7, 9, 1, 5, 10, 2, 8, 4, 6} {
		dbtest.Insert(t, &svc.DB.Appointments, &models.Appointment{
			UserID: 1, ClinicID: clinic.ID, PatientID: patient.ID,
			BookedAt: monthMiddle.Add(time.Duration(hour) * time.Hour),
			Status:   models.AppointmentConfirmed,
			Token:    fmt.Sprintf("tok_%d", hour),
		})
	}

	got, err := svc.FindAppointmentsBy(t.Context(), 1, libtime.TimeframeMonth, nil)
	if err != nil {
		t.Fatalf("FindAppointmentsBy: %v", err)
	}
	if len(got) != 10 {
		t.Fatalf("got %d appointments, want 10", len(got))
	}
	for i, apnt := range got {
		if want := fmt.Sprintf("tok_%d", 11-i); apnt.Token != want {
			t.Errorf("appointment %d = %s, want %s", i, apnt.Token, want)
		}
	}
}
