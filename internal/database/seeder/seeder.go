// Package seeder contains the logic to seed the DB with usable data.
package seeder

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/lib/avatar"
	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"golang.org/x/crypto/bcrypt"
)

const (
	seedAdminEmail    = "admin@seed.local"
	seedAdminPassword = "Admin123!"
	seedAdminName     = "Seed Admin"
	seedOwnerPassword = "SeedOwner123!"

	baselineClinicExtID = "seed-baseline-clinic-main"

	seedBatchSize = 200
)

var baselinePatientExtIDs = []string{
	"seed-baseline-patient-alma",
	"seed-baseline-patient-bruno",
	"seed-baseline-patient-carla",
}

var baselineAppointmentExtIDs = []string{
	"seed-baseline-appt-1",
	"seed-baseline-appt-2",
	"seed-baseline-appt-3",
}

func Run(ctx context.Context, db *database.Database, opts Options) (Result, error) {
	if db == nil {
		return Result{}, errors.New("db is nil")
	}

	opts = opts.withDefaults()
	result := Result{}

	ownerUser, baselineResult, err := seedBaseline(ctx, db, opts)
	if err != nil {
		return Result{}, err
	}
	result.add(baselineResult)

	if opts.RandomizedBulk {
		bulkResult, err := seedBulk(ctx, db, ownerUser, opts)
		if err != nil {
			return Result{}, err
		}
		result.add(bulkResult)
	}

	return result, nil
}

func seedBaseline(ctx context.Context, db *database.Database, opts Options) (models.User, Result, error) {
	ownerUser, createdOwner, err := resolveOwnerUser(ctx, db, opts)
	if err != nil {
		return models.User{}, Result{}, err
	}

	result := Result{}
	if createdOwner {
		result.UsersCreated++
	}

	if !opts.Baseline {
		return ownerUser, result, nil
	}

	clinic, createdClinic, err := ensureBaselineClinic(ctx, db, ownerUser)
	if err != nil {
		return models.User{}, Result{}, err
	}
	if createdClinic {
		result.ClinicsCreated++
	}

	patients, createdPatients, err := ensureBaselinePatients(ctx, db, ownerUser)
	if err != nil {
		return models.User{}, Result{}, err
	}
	result.PatientsCreated += createdPatients

	createdAppointments, err := ensureBaselineAppointments(ctx, db, ownerUser, clinic, patients)
	if err != nil {
		return models.User{}, Result{}, err
	}
	result.AppointmentsCreated += createdAppointments

	feedEventsCreated, err := seedFeedEvents(ctx, db, ownerUser)
	if err != nil {
		return models.User{}, Result{}, err
	}
	result.FeedEventsCreated += feedEventsCreated

	return ownerUser, result, nil
}

func resolveOwnerUser(ctx context.Context, db *database.Database, opts Options) (models.User, bool, error) {
	ownerEmail := strings.TrimSpace(opts.OwnerEmail)
	if ownerEmail == "" {
		return ensureAdminUser(ctx, db)
	}

	u := ant.Fields[models.User]()
	found, err := db.Ant.Users.Where(ant.Eq(&u.Email, ownerEmail)).First(ctx)
	if errors.Is(err, ant.ErrNotFound) {
		if !opts.EnsureOwner {
			return models.User{}, false, fmt.Errorf("owner user not found: %s", ownerEmail)
		}

		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(seedOwnerPassword), 12)
		if err != nil {
			return models.User{}, false, fmt.Errorf("hash seed owner password: %w", err)
		}

		user := models.User{
			UID:               models.NewUID(),
			Name:              "Seed Owner",
			Email:             ownerEmail,
			Password:          string(hashedPassword),
			ProfilePic:        avatar.DicebearAvatarURL(ownerEmail),
			Role:              models.UserRoleUser,
			ConfirmEmailToken: "",
		}
		if err := db.Ant.Users.Insert(ctx, &user); err != nil {
			return models.User{}, false, fmt.Errorf("create seed owner user: %w", err)
		}

		return user, true, nil
	}
	if err != nil {
		return models.User{}, false, fmt.Errorf("find seed owner user: %w", err)
	}

	return *found, false, nil
}

func ensureAdminUser(ctx context.Context, db *database.Database) (models.User, bool, error) {
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(seedAdminPassword), 12)
	if err != nil {
		return models.User{}, false, fmt.Errorf("hash seed admin password: %w", err)
	}

	u := ant.Fields[models.User]()
	found, err := db.Ant.Users.Where(ant.Eq(&u.Email, seedAdminEmail)).First(ctx)
	if errors.Is(err, ant.ErrNotFound) {
		user := models.User{
			UID:               models.NewUID(),
			Name:              seedAdminName,
			Email:             seedAdminEmail,
			Password:          string(hashedPassword),
			ProfilePic:        avatar.DicebearAvatarURL(seedAdminEmail),
			Role:              models.UserRoleAdmin,
			ConfirmEmailToken: "",
		}
		if err := db.Ant.Users.Insert(ctx, &user); err != nil {
			return models.User{}, false, fmt.Errorf("create seed admin user: %w", err)
		}

		return user, true, nil
	}
	if err != nil {
		return models.User{}, false, fmt.Errorf("find seed admin user: %w", err)
	}

	_, err = db.Ant.Users.Where(ant.Eq(&u.ID, found.ID)).Update(ctx,
		ant.Set(&u.Name, seedAdminName),
		ant.Set(&u.Role, models.UserRoleAdmin),
		ant.Set(&u.Password, string(hashedPassword)),
		ant.Set(&u.ProfilePic, avatar.DicebearAvatarURL(seedAdminEmail)),
		ant.Set(&u.ConfirmEmailToken, ""),
		ant.Set(&u.ConfirmEmailExpiresAt, time.Time{}),
	)
	if err != nil {
		return models.User{}, false, fmt.Errorf("update seed admin user: %w", err)
	}

	user, err := db.Ant.Users.Where(ant.Eq(&u.ID, found.ID)).First(ctx)
	if err != nil {
		return models.User{}, false, fmt.Errorf("reload seed admin user: %w", err)
	}

	return *user, false, nil
}

func ensureBaselineClinic(ctx context.Context, db *database.Database, owner models.User) (models.Clinic, bool, error) {
	c := ant.Fields[models.Clinic]()
	found, err := db.Ant.Clinics.Where(ant.Eq(&c.ExtID, baselineClinicExtID)).First(ctx)
	if errors.Is(err, ant.ErrNotFound) {
		clinic := models.Clinic{
			UID:        models.NewUID(),
			ExtID:      baselineClinicExtID,
			UserID:     owner.ID,
			Name:       "Seed Family Clinic",
			Email:      "clinic-main@seed.local",
			Phone:      "+52-55-1111-2222",
			ProfilePic: avatar.DicebearShapeAvatarURL(baselineClinicExtID),
			City:       "Monterrey", State: "NL", Country: "MX",
		}
		if err := db.Ant.Clinics.Insert(ctx, &clinic); err != nil {
			return models.Clinic{}, false, fmt.Errorf("create baseline clinic: %w", err)
		}

		return clinic, true, nil
	}
	if err != nil {
		return models.Clinic{}, false, fmt.Errorf("find baseline clinic: %w", err)
	}

	_, err = db.Ant.Clinics.Where(ant.Eq(&c.ID, found.ID)).Update(ctx,
		ant.Set(&c.UserID, owner.ID),
		ant.Set(&c.Name, "Seed Family Clinic"),
		ant.Set(&c.Email, "clinic-main@seed.local"),
		ant.Set(&c.Phone, "+52-55-1111-2222"),
		ant.Set(&c.ProfilePic, avatar.DicebearShapeAvatarURL(baselineClinicExtID)),
		ant.Set(&c.City, "Monterrey"),
		ant.Set(&c.State, "NL"),
		ant.Set(&c.Country, "MX"),
	)
	if err != nil {
		return models.Clinic{}, false, fmt.Errorf("update baseline clinic: %w", err)
	}

	clinic, err := db.Ant.Clinics.Where(ant.Eq(&c.ID, found.ID)).First(ctx)
	if err != nil {
		return models.Clinic{}, false, fmt.Errorf("reload baseline clinic: %w", err)
	}

	return *clinic, false, nil
}

func ensureBaselinePatients(ctx context.Context, db *database.Database, owner models.User) ([]models.Patient, int, error) {
	basePatients := []models.Patient{
		{
			ExtID:      baselinePatientExtIDs[0],
			UserID:     owner.ID,
			Name:       "Alma Rivera",
			Email:      "alma@seed.local",
			Phone:      "+52-55-2000-1001",
			ProfilePic: avatar.PravatarURL(baselinePatientExtIDs[0]),
			Age:        31,
		},
		{
			ExtID:      baselinePatientExtIDs[1],
			UserID:     owner.ID,
			Name:       "Bruno Chavez",
			Email:      "bruno@seed.local",
			Phone:      "+52-55-2000-1002",
			ProfilePic: avatar.PravatarURL(baselinePatientExtIDs[1]),
			Age:        42,
		},
		{
			ExtID:      baselinePatientExtIDs[2],
			UserID:     owner.ID,
			Name:       "Carla Medina",
			Email:      "carla@seed.local",
			Phone:      "+52-55-2000-1003",
			ProfilePic: avatar.PravatarURL(baselinePatientExtIDs[2]),
			Age:        28,
		},
	}

	p := ant.Fields[models.Patient]()
	patients := make([]models.Patient, 0, len(basePatients))
	created := 0

	for _, desired := range basePatients {
		found, err := db.Ant.Patients.Where(ant.Eq(&p.ExtID, desired.ExtID)).First(ctx)
		if errors.Is(err, ant.ErrNotFound) {
			desired.UID = models.NewUID()
			if err := db.Ant.Patients.Insert(ctx, &desired); err != nil {
				return nil, 0, fmt.Errorf("create baseline patient %s: %w", desired.ExtID, err)
			}
			patients = append(patients, desired)
			created++
			continue
		}
		if err != nil {
			return nil, 0, fmt.Errorf("find baseline patient %s: %w", desired.ExtID, err)
		}

		_, err = db.Ant.Patients.Where(ant.Eq(&p.ID, found.ID)).Update(ctx,
			ant.Set(&p.UserID, owner.ID),
			ant.Set(&p.Name, desired.Name),
			ant.Set(&p.Email, desired.Email),
			ant.Set(&p.Phone, desired.Phone),
			ant.Set(&p.ProfilePic, desired.ProfilePic),
			ant.Set(&p.Age, desired.Age),
		)
		if err != nil {
			return nil, 0, fmt.Errorf("update baseline patient %s: %w", desired.ExtID, err)
		}

		patient, err := db.Ant.Patients.Where(ant.Eq(&p.ID, found.ID)).First(ctx)
		if err != nil {
			return nil, 0, fmt.Errorf("reload baseline patient %s: %w", desired.ExtID, err)
		}

		patients = append(patients, *patient)
	}

	return patients, created, nil
}

func ensureBaselineAppointments(ctx context.Context, db *database.Database, owner models.User, clinic models.Clinic, patients []models.Patient) (int, error) {
	if len(patients) == 0 {
		return 0, nil
	}

	now := time.Now().UTC()
	bookedAt := []time.Time{
		now.Add(48 * time.Hour),
		now.Add(72 * time.Hour),
		now.Add(7 * 24 * time.Hour),
	}

	a := ant.Fields[models.Appointment]()
	created := 0
	for i, extID := range baselineAppointmentExtIDs {
		patient := patients[i%len(patients)]
		booked := bookedAt[i%len(bookedAt)]
		summary := fmt.Sprintf("Baseline follow-up #%d", i+1)

		found, err := db.Ant.Appointments.Where(ant.Eq(&a.ExtID, extID)).First(ctx)
		if errors.Is(err, ant.ErrNotFound) {
			candidate := models.Appointment{
				UID:       models.NewUID(),
				ExtID:     extID,
				UserID:    owner.ID,
				ClinicID:  clinic.ID,
				PatientID: patient.ID,
				BookedAt:  booked,
				Timezone:  models.DefaultTimezone,
				Status:    models.AppointmentConfirmed,
				Summary:   summary,
				Token:     fmt.Sprintf("seed-baseline-token-%d", i+1),
			}
			if err := db.Ant.Appointments.Insert(ctx, &candidate); err != nil {
				return 0, fmt.Errorf("create baseline appointment %s: %w", extID, err)
			}
			created++
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("find baseline appointment %s: %w", extID, err)
		}

		_, err = db.Ant.Appointments.Where(ant.Eq(&a.ID, found.ID)).Update(ctx,
			ant.Set(&a.UserID, owner.ID),
			ant.Set(&a.ClinicID, clinic.ID),
			ant.Set(&a.PatientID, patient.ID),
			ant.Set(&a.BookedAt, booked),
			ant.Set(&a.Timezone, models.DefaultTimezone),
			ant.Set(&a.Status, models.AppointmentConfirmed),
			ant.Set(&a.Summary, summary),
		)
		if err != nil {
			return 0, fmt.Errorf("update baseline appointment %s: %w", extID, err)
		}
	}

	return created, nil
}

func seedFeedEvents(ctx context.Context, db *database.Database, owner models.User) (int, error) {
	a := ant.Fields[models.Appointment]()
	f := ant.Fields[models.FeedEvent]()
	ownerAppointmentUIDs := ant.SubOf(db.Ant.Appointments.WithDeleted().Where(ant.Eq(&a.UserID, owner.ID)), &a.UID)
	if _, err := db.Ant.FeedEvents.
		Where(ant.Eq(&f.FeedEventableType, "appointments"), ant.InSub(&f.FeedEventableID, ownerAppointmentUIDs)).
		Delete(ctx); err != nil {
		return 0, fmt.Errorf("delete old feed events: %w", err)
	}

	rows, err := db.Ant.Appointments.
		Where(ant.Eq(&a.UserID, owner.ID)).
		OrderByDesc(&a.CreatedAt).
		Limit(20).
		All(ctx)
	if err != nil {
		return 0, fmt.Errorf("fetch appointments for feed events: %w", err)
	}

	if len(rows) == 0 {
		return 0, nil
	}

	patientIDs := make([]uint, 0, len(rows))
	for _, row := range rows {
		patientIDs = append(patientIDs, row.PatientID)
	}
	p := ant.Fields[models.Patient]()
	patientRows, err := db.Ant.Patients.Where(ant.In(&p.ID, patientIDs...)).All(ctx)
	if err != nil {
		return 0, fmt.Errorf("fetch patients for feed events: %w", err)
	}
	patientsByID := make(map[uint]models.Patient, len(patientRows))
	for _, patient := range patientRows {
		patientsByID[patient.ID] = *patient
	}

	actions := []models.EventAction{
		models.EventActionCreated,
		models.EventActionUpdated,
		models.EventActionConfirmed,
		models.EventActionCompleted,
		models.EventActionCanceled,
	}

	now := time.Now().UTC()
	created := 0
	for i, row := range rows {
		apnt := *row
		apnt.Patient = patientsByID[apnt.PatientID]
		eventCount := 1 + (i % 3)
		for j := 0; j < eventCount && j < len(actions); j++ {
			action := actions[j]
			offset := time.Duration(i*30+j*15) * time.Minute
			actorName := owner.Name
			if actorName == "" {
				actorName = "Seed Admin"
			}
			actorURL := ""
			if owner.UID != "" {
				actorURL = "/users/" + owner.UID
			}
			event := models.NewFeedEvent(action, actorName, owner.UID, actorURL, apnt)
			event.UID = models.NewUID()
			event.OcurredAt = now.Add(-offset)
			if err := db.Ant.FeedEvents.Insert(ctx, &event); err != nil {
				return 0, fmt.Errorf("create feed event for appointment %s: %w", apnt.UID, err)
			}
			created++
		}
	}

	return created, nil
}

func seedBulk(ctx context.Context, db *database.Database, owner models.User, opts Options) (Result, error) {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	runID := time.Now().Unix()

	result := Result{}

	createdUsers, err := createBulkUsers(ctx, db, rng, runID, opts.BulkUsers)
	if err != nil {
		return Result{}, err
	}
	result.UsersCreated += createdUsers

	clinics, createdClinics, err := createBulkClinics(ctx, db, owner, rng, runID, opts.BulkClinics)
	if err != nil {
		return Result{}, err
	}
	result.ClinicsCreated += createdClinics

	patients, createdPatients, err := createBulkPatients(ctx, db, owner, rng, runID, opts.BulkPatients)
	if err != nil {
		return Result{}, err
	}
	result.PatientsCreated += createdPatients

	createdAppointments, err := createBulkAppointments(ctx, db, owner, rng, runID, clinics, patients, opts.BulkAppointments)
	if err != nil {
		return Result{}, err
	}
	result.AppointmentsCreated += createdAppointments

	createdPast, err := createBulkPastAppointments(ctx, db, owner, rng, runID, clinics, patients, opts.BulkPastAppointments, opts.BulkPastMonths, time.Now())
	if err != nil {
		return Result{}, err
	}
	result.AppointmentsCreated += createdPast

	feedEventsCreated, err := seedFeedEvents(ctx, db, owner)
	if err != nil {
		return Result{}, err
	}
	result.FeedEventsCreated += feedEventsCreated

	return result, nil
}

func createBulkUsers(ctx context.Context, db *database.Database, rng *rand.Rand, runID int64, count int) (int, error) {
	if count <= 0 {
		return 0, nil
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte("SeedUser123!"), 12)
	if err != nil {
		return 0, fmt.Errorf("hash bulk user password: %w", err)
	}

	users := make([]*models.User, 0, count)
	for i := range count {
		users = append(users, &models.User{
			UID:               models.NewUID(),
			Name:              fmt.Sprintf("Seed User %d", i+1),
			Email:             fmt.Sprintf("seed.user.%d.%d@seed.local", runID, i+1),
			Password:          string(hashedPassword),
			ProfilePic:        avatar.DicebearFunEmojiAvatarURL(fmt.Sprintf("seed-user-%d-%d", runID, i+1)),
			Role:              models.UserRoleUser,
			Timezone:          "America/Mexico_City",
			Phone:             fmt.Sprintf("+52-55-%04d-%04d", rng.Intn(10000), rng.Intn(10000)),
			ConfirmEmailToken: "",
		})
	}

	created, err := db.Ant.Users.InsertMany(ctx, users, ant.BatchSize(seedBatchSize))
	if err != nil {
		return 0, fmt.Errorf("create bulk users: %w", err)
	}

	return int(created), nil
}

func createBulkClinics(ctx context.Context, db *database.Database, owner models.User, rng *rand.Rand, runID int64, count int) ([]models.Clinic, int, error) {
	if count <= 0 {
		return nil, 0, nil
	}

	clinics := make([]*models.Clinic, 0, count)
	for i := range count {
		extID := fmt.Sprintf("seed-bulk-clinic-%d-%d", runID, i+1)
		clinics = append(clinics, &models.Clinic{
			UID:        models.NewUID(),
			ExtID:      extID,
			UserID:     owner.ID,
			Name:       fmt.Sprintf("Seed Clinic %d", i+1),
			Email:      fmt.Sprintf("clinic.%d.%d@seed.local", runID, i+1),
			Phone:      fmt.Sprintf("+52-81-%04d-%04d", rng.Intn(10000), rng.Intn(10000)),
			ProfilePic: avatar.DicebearShapeAvatarURL(extID),
			City:       "Monterrey", State: "NL", Country: "MX",
		})
	}

	created, err := db.Ant.Clinics.InsertMany(ctx, clinics, ant.BatchSize(seedBatchSize))
	if err != nil {
		return nil, 0, fmt.Errorf("create bulk clinics: %w", err)
	}

	inserted := make([]models.Clinic, len(clinics))
	for i, clinic := range clinics {
		inserted[i] = *clinic
	}

	return inserted, int(created), nil
}

func createBulkPatients(ctx context.Context, db *database.Database, owner models.User, rng *rand.Rand, runID int64, count int) ([]models.Patient, int, error) {
	if count <= 0 {
		return nil, 0, nil
	}

	patients := make([]*models.Patient, 0, count)
	for i := range count {
		patients = append(patients, &models.Patient{
			UID:        models.NewUID(),
			ExtID:      fmt.Sprintf("seed-bulk-patient-%d-%d", runID, i+1),
			UserID:     owner.ID,
			Name:       fmt.Sprintf("Seed Patient %d", i+1),
			Email:      fmt.Sprintf("patient.%d.%d@seed.local", runID, i+1),
			Phone:      fmt.Sprintf("+52-55-%04d-%04d", rng.Intn(10000), rng.Intn(10000)),
			ProfilePic: avatar.PravatarURL(fmt.Sprintf("seed-bulk-patient-%d-%d", runID, i+1)),
			Age:        18 + rng.Intn(63),
		})
	}

	created, err := db.Ant.Patients.InsertMany(ctx, patients, ant.BatchSize(seedBatchSize))
	if err != nil {
		return nil, 0, fmt.Errorf("create bulk patients: %w", err)
	}

	inserted := make([]models.Patient, len(patients))
	for i, patient := range patients {
		inserted[i] = *patient
	}

	return inserted, int(created), nil
}

func createBulkAppointments(ctx context.Context, db *database.Database, owner models.User, rng *rand.Rand, runID int64, clinics []models.Clinic, patients []models.Patient, count int) (int, error) {
	if count <= 0 || len(clinics) == 0 || len(patients) == 0 {
		return 0, nil
	}

	appointments := make([]*models.Appointment, 0, count)
	baseTime := time.Now().UTC().Add(24 * time.Hour)

	for i := range count {
		clinic := clinics[rng.Intn(len(clinics))]
		patient := patients[rng.Intn(len(patients))]

		appointments = append(appointments, &models.Appointment{
			UID:       models.NewUID(),
			ExtID:     fmt.Sprintf("seed-bulk-appointment-%d-%d", runID, i+1),
			UserID:    owner.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  baseTime.Add(time.Duration(i) * 45 * time.Minute),
			Timezone:  models.DefaultTimezone,
			Duration:  45,
			Status:    models.AppointmentPending,
			Summary:   fmt.Sprintf("Seed appointment #%d", i+1),
			Token:     fmt.Sprintf("seed-bulk-token-%d-%d", runID, i+1),
		})
	}

	created, err := db.Ant.Appointments.InsertMany(ctx, appointments, ant.BatchSize(seedBatchSize))
	if err != nil {
		return 0, fmt.Errorf("create bulk appointments: %w", err)
	}

	return int(created), nil
}

// createBulkPastAppointments creates priced appointments booked between the
// start of the month months-1 before now's and an hour before now: mostly
// done, some canceled or still pending.
func createBulkPastAppointments(ctx context.Context, db *database.Database, owner models.User, rng *rand.Rand, runID int64, clinics []models.Clinic, patients []models.Patient, count, months int, now time.Time) (int, error) {
	if count <= 0 || len(clinics) == 0 || len(patients) == 0 {
		return 0, nil
	}

	monthStart, _ := libtime.TimeframeBounds(now, models.DefaultTimezone, libtime.TimeframeMonth)
	start := monthStart.AddDate(0, -(max(months, 1) - 1), 0)
	span := now.Add(-time.Hour).Sub(start)

	appointments := make([]*models.Appointment, 0, count)
	for i := range count {
		clinic := clinics[rng.Intn(len(clinics))]
		patient := patients[rng.Intn(len(patients))]
		bookedAt := start.Add(time.Duration(rng.Int63n(int64(span)))).UTC()
		price := (300 + rng.Intn(35)*50) * 100

		appointment := &models.Appointment{
			UID:       models.NewUID(),
			ExtID:     fmt.Sprintf("seed-bulk-past-appointment-%d-%d", runID, i+1),
			UserID:    owner.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  bookedAt,
			Timezone:  models.DefaultTimezone,
			Duration:  45,
			Price:     price,
			Status:    models.AppointmentDone,
			DoneAt:    bookedAt.Add(45 * time.Minute),
			Summary:   fmt.Sprintf("Seed past appointment #%d", i+1),
			Token:     fmt.Sprintf("seed-bulk-past-token-%d-%d", runID, i+1),
		}
		switch roll := rng.Intn(10); {
		case roll == 0:
			appointment.Status = models.AppointmentCanceled
			appointment.DoneAt = time.Time{}
			appointment.CanceledAt = bookedAt.Add(-24 * time.Hour)
		case roll == 1:
			appointment.Status = models.AppointmentPending
			appointment.DoneAt = time.Time{}
		}

		appointments = append(appointments, appointment)
	}

	created, err := db.Ant.Appointments.InsertMany(ctx, appointments, ant.BatchSize(seedBatchSize))
	if err != nil {
		return 0, fmt.Errorf("create bulk past appointments: %w", err)
	}

	return int(created), nil
}
