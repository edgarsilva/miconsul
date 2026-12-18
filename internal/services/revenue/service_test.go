package revenue

import (
	"context"
	"fmt"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"go.opentelemetry.io/otel/trace/noop"
)

func TestReport(t *testing.T) {
	svc := newRevenueServiceForTests(t)
	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	now := time.Date(2026, time.November, 2, 13, 0, 0, 0, mx)

	north := models.Clinic{UserID: 1, Name: "North"}
	south := models.Clinic{UserID: 1, Name: "South"}
	for _, clinic := range []*models.Clinic{&north, &south} {
		dbtest.Insert(t, &svc.DB.Clinics, clinic)
	}
	execSQL(t, svc.DB, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", south.ID)

	alma := models.Patient{UserID: 1, Name: "Alma", Age: 30, Phone: "555", Email: "alma@example.com"}
	bruno := models.Patient{UserID: 1, Name: "Bruno", Age: 40, Phone: "556", Email: "bruno@example.com"}
	for _, patient := range []*models.Patient{&alma, &bruno} {
		dbtest.Insert(t, &svc.DB.Patients, patient)
	}
	execSQL(t, svc.DB, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", bruno.ID)

	bookings := []struct {
		name     string
		userID   uint
		clinicID uint
		bookedAt time.Time
		status   models.AppointmentStatus
		price    int
	}{
		{"this month", 1, north.ID, time.Date(2026, time.November, 1, 9, 0, 0, 0, mx), models.AppointmentDone, 100000},
		{"later today", 1, north.ID, time.Date(2026, time.November, 2, 18, 0, 0, 0, mx), models.AppointmentDone, 50000},
		{"November in UTC", 1, north.ID, time.Date(2026, time.October, 31, 22, 0, 0, 0, mx), models.AppointmentDone, 70000},
		{"deleted clinic", 1, south.ID, time.Date(2026, time.October, 10, 9, 0, 0, 0, mx), models.AppointmentDone, 90000},
		{"canceled", 1, north.ID, time.Date(2026, time.October, 12, 9, 0, 0, 0, mx), models.AppointmentCanceled, 99900},
		{"other user", 2, north.ID, time.Date(2026, time.October, 12, 9, 0, 0, 0, mx), models.AppointmentDone, 99900},
		{"12th month", 1, north.ID, time.Date(2025, time.December, 1, 9, 0, 0, 0, mx), models.AppointmentDone, 30000},
		{"13th month: average only", 1, north.ID, time.Date(2025, time.November, 30, 9, 0, 0, 0, mx), models.AppointmentDone, 99900},
		{"14 months ago", 1, north.ID, time.Date(2025, time.October, 31, 9, 0, 0, 0, mx), models.AppointmentDone, 99900},
	}
	for i, b := range bookings {
		apnt := models.Appointment{
			UserID:    b.userID,
			ClinicID:  b.clinicID,
			PatientID: patientFor(b.clinicID, south.ID, alma.ID, bruno.ID),
			BookedAt:  b.bookedAt,
			Status:    b.status,
			Price:     b.price,
			Token:     fmt.Sprintf("tok_revenue_%d", i),
		}
		dbtest.Insert(t, &svc.DB.Appointments, &apnt)
	}

	removed := models.Appointment{
		UserID:    1,
		ClinicID:  north.ID,
		PatientID: alma.ID,
		BookedAt:  time.Date(2026, time.November, 1, 10, 0, 0, 0, mx),
		Status:    models.AppointmentDone,
		Price:     77700,
		Token:     "tok_revenue_removed",
	}
	dbtest.Insert(t, &svc.DB.Appointments, &removed)
	execSQL(t, svc.DB, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", removed.ID)

	t.Run("months", func(t *testing.T) {
		report, err := svc.Report(t.Context(), 1, now, time.Time{})
		if err != nil {
			t.Fatalf("Report: %v", err)
		}
		if len(report.Months) != 12 {
			t.Fatalf("months = %d, want 12", len(report.Months))
		}

		want := map[string][2]int{
			"2026-11": {100000, 1},
			"2026-10": {160000, 2},
			"2025-12": {30000, 1},
		}
		for _, m := range report.Months {
			key := m.Start.Format("2006-01")
			got := [2]int{m.Total, m.Appointments}
			if got != want[key] {
				t.Errorf("%s = %v, want %v", key, got, want[key])
			}
		}
		if got := report.Selected.Start.Format("2006-01"); got != "2026-11" {
			t.Errorf("selected = %s, want the current month", got)
		}
		const (
			october2026Total  = 160000
			december2025Total = 30000
			november2025Total = 99900
		)
		wantAverage := (october2026Total + december2025Total + november2025Total) / 12
		if report.MonthlyAverage != wantAverage {
			t.Errorf("monthly average = %d, want %d", report.MonthlyAverage, wantAverage)
		}
		if len(report.Clinics) != 1 || report.Clinics[0].Name != "North" || report.Clinics[0].Total != 100000 {
			t.Errorf("clinics = %+v, want North with 100000", report.Clinics)
		}
	})

	t.Run("selected month by patient, deleted patients included", func(t *testing.T) {
		october := time.Date(2026, time.October, 1, 0, 0, 0, 0, mx)
		report, err := svc.Report(t.Context(), 1, now, october)
		if err != nil {
			t.Fatalf("Report: %v", err)
		}

		want := []models.RevenuePatient{
			{UID: alma.UID, Name: "Alma", Total: 70000, Appointments: 1, LastAppointment: time.Date(2026, time.October, 31, 22, 0, 0, 0, mx)},
			{UID: bruno.UID, Name: "Bruno", Deleted: true, Total: 90000, Appointments: 1, LastAppointment: time.Date(2026, time.October, 10, 9, 0, 0, 0, mx)},
		}
		if len(report.Patients) != len(want) || report.PatientCount != len(want) {
			t.Fatalf("patients = %+v (count %d), want %+v", report.Patients, report.PatientCount, want)
		}
		for i, w := range want {
			got := report.Patients[i]
			if got.UID != w.UID || got.Name != w.Name || got.Deleted != w.Deleted || got.Total != w.Total ||
				got.Appointments != w.Appointments || !got.LastAppointment.Equal(w.LastAppointment) {
				t.Errorf("patient %d = %+v, want %+v", i, got, w)
			}
		}
	})

	t.Run("selected month by clinic, deleted clinics included", func(t *testing.T) {
		october := time.Date(2026, time.October, 1, 0, 0, 0, 0, mx)
		report, err := svc.Report(t.Context(), 1, now, october)
		if err != nil {
			t.Fatalf("Report: %v", err)
		}

		want := []struct {
			uid     string
			name    string
			deleted bool
			total   int
		}{{south.UID, "South", true, 90000}, {north.UID, "North", false, 70000}}
		if len(report.Clinics) != len(want) {
			t.Fatalf("clinics = %+v, want %d", report.Clinics, len(want))
		}
		for i, w := range want {
			got := report.Clinics[i]
			if got.UID != w.uid || got.Name != w.name || got.Deleted != w.deleted || got.Total != w.total {
				t.Errorf("clinic %d = %+v, want %+v", i, got, w)
			}
		}
	})

	t.Run("a month outside the report means the current month", func(t *testing.T) {
		old := time.Date(2020, time.January, 1, 0, 0, 0, 0, mx)
		report, err := svc.Report(t.Context(), 1, now, old)
		if err != nil {
			t.Fatalf("Report: %v", err)
		}
		if got := report.Selected.Start.Format("2006-01"); got != "2026-11" {
			t.Errorf("selected = %s, want 2026-11", got)
		}
	})
}

func TestReportListsTheTenMostRecentPatients(t *testing.T) {
	svc := newRevenueServiceForTests(t)
	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	now := time.Date(2026, time.November, 20, 13, 0, 0, 0, mx)

	for day := 1; day <= 12; day++ {
		patient := models.Patient{UserID: 1, Name: fmt.Sprintf("Patient %02d", day), Age: 30, Phone: "555", Email: fmt.Sprintf("p%d@example.com", day)}
		dbtest.Insert(t, &svc.DB.Patients, &patient)
		apnt := models.Appointment{
			UserID:    1,
			ClinicID:  1,
			PatientID: patient.ID,
			BookedAt:  time.Date(2026, time.November, day, 9, 0, 0, 0, mx),
			Status:    models.AppointmentDone,
			Price:     10000,
			Token:     fmt.Sprintf("tok_recent_%d", day),
		}
		dbtest.Insert(t, &svc.DB.Appointments, &apnt)
	}

	report, err := svc.Report(t.Context(), 1, now, time.Time{})
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	if len(report.Patients) != 10 || report.PatientCount != 12 {
		t.Fatalf("patients = %d of %d, want 10 of 12", len(report.Patients), report.PatientCount)
	}
	if first, last := report.Patients[0].Name, report.Patients[9].Name; first != "Patient 12" || last != "Patient 03" {
		t.Errorf("patients run %s to %s, want Patient 12 to Patient 03", first, last)
	}
}

func TestReportNamesOnlyTheUsersOwnPatientsAndClinics(t *testing.T) {
	svc := newRevenueServiceForTests(t)
	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	now := time.Date(2026, time.November, 20, 13, 0, 0, 0, mx)

	theirClinic := models.Clinic{UserID: 2, Name: "Their Clinic"}
	dbtest.Insert(t, &svc.DB.Clinics, &theirClinic)
	theirPatient := models.Patient{UserID: 2, Name: "Their Patient", Age: 30, Phone: "555", Email: "their@example.com"}
	dbtest.Insert(t, &svc.DB.Patients, &theirPatient)
	crossed := models.Appointment{
		UserID:    1,
		ClinicID:  theirClinic.ID,
		PatientID: theirPatient.ID,
		BookedAt:  time.Date(2026, time.November, 3, 9, 0, 0, 0, mx),
		Status:    models.AppointmentDone,
		Price:     10000,
		Token:     "tok_crossed",
	}
	dbtest.Insert(t, &svc.DB.Appointments, &crossed)

	report, err := svc.Report(t.Context(), 1, now, time.Time{})
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	if len(report.Patients) != 1 || report.Patients[0].Name != "" || report.Patients[0].UID != "" {
		t.Errorf("patients = %+v, want one without another user's patient name", report.Patients)
	}
	if len(report.Clinics) != 1 || report.Clinics[0].Name != "" || report.Clinics[0].UID != "" {
		t.Errorf("clinics = %+v, want one without another user's clinic name", report.Clinics)
	}
}

func TestParseMonth(t *testing.T) {
	start, ok := ParseMonth("2026-10")
	if !ok || start.Format("2006-01-02 15:04 MST") != "2026-10-01 00:00 CST" {
		t.Errorf("ParseMonth(2026-10) = %v, %t", start, ok)
	}
	for _, bad := range []string{"", "2026-13", "october", "2026-10-01"} {
		if _, ok := ParseMonth(bad); ok {
			t.Errorf("ParseMonth(%q) ok, want not a month", bad)
		}
	}
}

func newRevenueServiceForTests(t *testing.T) *service {
	t.Helper()

	db := dbtest.New(t)

	svc, err := NewService(&server.Server{
		DB:             db,
		TracerProvider: noop.NewTracerProvider(),
	})
	if err != nil {
		t.Fatalf("new revenue service: %v", err)
	}

	return svc
}

// patientFor books the deleted clinic's appointments for bruno and the rest
// for alma.
func patientFor(clinicID, southID, almaID, brunoID uint) uint {
	if clinicID == southID {
		return brunoID
	}

	return almaID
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
