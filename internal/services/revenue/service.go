package revenue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
)

// reportMonths is how many months the revenue page covers, current included.
const reportMonths = 12

// averageMonths is how many complete months before the current one the
// monthly average covers.
const averageMonths = 12

// recentPatients is how many of the selected month's patients the report
// lists, most recently seen first.
const recentPatients = 10

type service struct {
	*server.Server
}

func NewService(s *server.Server) (*service, error) {
	if s == nil {
		return nil, errors.New("revenue service requires a non-nil server")
	}

	return &service{Server: s}, nil
}

// Report returns the user's revenue for the last 12 months up to now, newest
// first, the selected month's revenue by clinic and by its 10 most recently
// seen patients, and the monthly average of
// the 12 complete months before the current one. Months follow the clinic
// timezone; a selected month outside the report means the current month.
func (s *service) Report(ctx context.Context, userID uint, now time.Time, selected time.Time) (models.RevenueReport, error) {
	ctx, span := s.Trace(ctx, "revenue/service:Report")
	defer span.End()

	monthStarts := lastMonthStarts(now, max(reportMonths, averageMonths+1))
	if !slices.ContainsFunc(monthStarts[:reportMonths], selected.Equal) {
		selected = monthStarts[0]
	}

	done, err := s.doneAppointments(ctx, userID, monthStarts[len(monthStarts)-1], now)
	if err != nil {
		return models.RevenueReport{}, fmt.Errorf("load done appointments: %w", err)
	}

	months := make([]models.RevenueMonth, len(monthStarts))
	for i, start := range monthStarts {
		months[i].Start = start
	}

	byPatient := map[uint]models.RevenuePatient{}
	patientIDs := []uint{}
	byClinic := map[uint]models.RevenueClinic{}
	clinicIDs := []uint{}
	for _, a := range done {
		start := libtime.BoM(libtime.InTimezone(a.BookedAt, models.DefaultTimezone))
		i := slices.IndexFunc(monthStarts, start.Equal)
		if i < 0 {
			continue
		}
		months[i].Total += a.Price
		months[i].Appointments++

		if !start.Equal(selected) {
			continue
		}
		patient, seen := byPatient[a.PatientID]
		if !seen {
			patientIDs = append(patientIDs, a.PatientID)
		}
		patient.Total += a.Price
		patient.Appointments++
		if bookedAt := libtime.InTimezone(a.BookedAt, models.DefaultTimezone); bookedAt.After(patient.LastAppointment) {
			patient.LastAppointment = bookedAt
		}
		byPatient[a.PatientID] = patient

		clinic, seen := byClinic[a.ClinicID]
		if !seen {
			clinicIDs = append(clinicIDs, a.ClinicID)
		}
		clinic.Total += a.Price
		clinic.Appointments++
		byClinic[a.ClinicID] = clinic
	}

	if err := s.namePatients(ctx, userID, byPatient, patientIDs); err != nil {
		return models.RevenueReport{}, fmt.Errorf("load patient names: %w", err)
	}
	if err := s.nameClinics(ctx, userID, byClinic, clinicIDs); err != nil {
		return models.RevenueReport{}, fmt.Errorf("load clinic names: %w", err)
	}

	patients := make([]models.RevenuePatient, 0, len(byPatient))
	for _, id := range patientIDs {
		patients = append(patients, byPatient[id])
	}
	slices.SortStableFunc(patients, func(a, b models.RevenuePatient) int {
		return cmp.Or(b.LastAppointment.Compare(a.LastAppointment), cmp.Compare(a.Name, b.Name))
	})

	clinics := make([]models.RevenueClinic, 0, len(byClinic))
	for _, id := range clinicIDs {
		clinics = append(clinics, byClinic[id])
	}
	slices.SortStableFunc(clinics, func(a, b models.RevenueClinic) int {
		return cmp.Compare(b.Total, a.Total)
	})

	completed := 0
	for _, m := range months[1 : averageMonths+1] {
		completed += m.Total
	}

	report := models.RevenueReport{
		Months:         months[:reportMonths],
		Selected:       months[slices.IndexFunc(monthStarts, selected.Equal)],
		Patients:       patients[:min(len(patients), recentPatients)],
		PatientCount:   len(patients),
		Clinics:        clinics,
		MonthlyAverage: completed / averageMonths,
	}

	return report, nil
}

// ParseMonth parses a YYYY-MM month as its first day in the clinic timezone;
// ok is false when value is not a month.
func ParseMonth(value string) (start time.Time, ok bool) {
	loc, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		return time.Time{}, false
	}

	start, err = time.ParseInLocation("2006-01", value, loc)
	if err != nil {
		return time.Time{}, false
	}

	return start, true
}

// doneAppointments returns the price, patient, clinic and booking time of the
// user's done appointments booked in [start, end), deleted ones left out.
func (s *service) doneAppointments(ctx context.Context, userID uint, start, end time.Time) ([]*models.Appointment, error) {
	a := ant.Fields[models.Appointment]()

	return s.DB.Ant.Appointments.
		Where(
			ant.Eq(&a.UserID, userID),
			ant.Eq(&a.Status, models.AppointmentDone),
			ant.Gte(&a.BookedAt, start.UTC()),
			ant.Lt(&a.BookedAt, end.UTC()),
			ant.IsNull(&a.DeletedAt),
		).
		Column(&a.BookedAt).
		Column(&a.Price).
		Column(&a.PatientID).
		Column(&a.ClinicID).
		All(ctx)
}

// namePatients fills in the uids and names of the user's patients, deleted
// ones included.
func (s *service) namePatients(ctx context.Context, userID uint, byPatient map[uint]models.RevenuePatient, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}

	p := ant.Fields[models.Patient]()
	patients, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UserID, userID), ant.In(&p.ID, ids...)).
		Column(&p.ID).
		Column(&p.UID).
		Column(&p.Name).
		Column(&p.DeletedAt).
		All(ctx)
	if err != nil {
		return err
	}

	for _, patient := range patients {
		named, ok := byPatient[patient.ID]
		if !ok {
			continue
		}
		named.UID = patient.UID
		named.Name = patient.Name
		named.Deleted = patient.DeletedAt.Valid
		byPatient[patient.ID] = named
	}

	return nil
}

// nameClinics fills in the names of the user's clinics, deleted ones included.
func (s *service) nameClinics(ctx context.Context, userID uint, byClinic map[uint]models.RevenueClinic, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}

	c := ant.Fields[models.Clinic]()
	clinics, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UserID, userID), ant.In(&c.ID, ids...)).
		Column(&c.ID).
		Column(&c.Name).
		Column(&c.DeletedAt).
		All(ctx)
	if err != nil {
		return err
	}

	for _, clinic := range clinics {
		named, ok := byClinic[clinic.ID]
		if !ok {
			continue
		}
		named.Name = clinic.Name
		named.Deleted = clinic.DeletedAt.Valid
		byClinic[clinic.ID] = named
	}

	return nil
}

// lastMonthStarts returns the first day, in the clinic timezone, of the month
// that contains now and of the n-1 months before it, newest first.
func lastMonthStarts(now time.Time, n int) []time.Time {
	current, _ := libtime.TimeframeBounds(now, models.DefaultTimezone, libtime.TimeframeMonth)

	starts := make([]time.Time, n)
	for i := range n {
		starts[i] = current.AddDate(0, -i, 0)
	}

	return starts
}
