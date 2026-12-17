package models

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/skudra-go/ant"
)

func TestAppointmentHelpers(t *testing.T) {
	apnt := &Appointment{}

	apnt.Price = 12345
	if got := apnt.PriceInputValue(); got != "123.45" {
		t.Fatalf("unexpected price input value %q", got)
	}

	apnt.UID = "apnt_1"
	apnt.Token = "tok_1"
	if got := apnt.ConfirmPath(); got != "/p/a/tok_1/confirm" {
		t.Fatalf("unexpected confirm path %q", got)
	}
	if got := apnt.CancelPath(); got != "/p/a/tok_1/cancel" {
		t.Fatalf("unexpected cancel path %q", got)
	}
	apnt.BookedAt = time.Date(2026, 1, 2, 15, 4, 0, 0, time.UTC)
	apnt.Timezone = "America/Mexico_City"
	if local := apnt.BookedAtInLocalTime(); local.IsZero() {
		t.Fatalf("expected localized booked time")
	}
}

func TestAppointmentIsBookedAtChanged(t *testing.T) {
	apnt := Appointment{BookedAt: time.Date(2026, 12, 1, 16, 30, 42, 500, time.UTC)}

	if apnt.IsBookedAtChanged(time.Date(2026, 12, 1, 16, 30, 0, 0, time.UTC)) {
		t.Errorf("same minute (the form drops seconds) must not count as a change")
	}
	if !apnt.IsBookedAtChanged(time.Date(2026, 12, 1, 16, 35, 0, 0, time.UTC)) {
		t.Errorf("a new minute must count as a change")
	}
	if !apnt.IsBookedAtChanged(time.Date(2026, 12, 2, 16, 30, 0, 0, time.UTC)) {
		t.Errorf("a new day must count as a change")
	}
}

func TestScopesAndBaseHelpers(t *testing.T) {
	addr := Address{Line1: "L1", Line2: "L2", City: "City", State: "State", Country: "Country", Zip: "123"}
	if got := addr.FullAddress(" "); !strings.Contains(got, "City") {
		t.Fatalf("expected full address composition, got %q", got)
	}

	countries := Countries()
	if len(countries) < 3 {
		t.Fatalf("expected countries catalog, got %d", len(countries))
	}
}

func TestClinicAndPatientHelpers(t *testing.T) {
	clinic := &Clinic{Name: "Clinic Name", Price: 2500, ProfilePic: "clinic.png"}
	if clinic.AvatarPic() != "clinic.png" {
		t.Fatalf("unexpected clinic avatar")
	}
	if clinic.PriceInputValue() != "25.00" {
		t.Fatalf("unexpected clinic price input value %q", clinic.PriceInputValue())
	}

	patient := &Patient{Name: "Patient", Age: 20, Phone: "123", Email: "<script>alert(1)</script>a@b.com", ProfilePic: "patient.png"}
	patient.Sanitize()
	if strings.Contains(patient.Email, "<script") {
		t.Fatalf("expected sanitized email, got %q", patient.Email)
	}
	if patient.ProfilePicPath() != "patient.png" || patient.AvatarPic() != "patient.png" {
		t.Fatalf("unexpected patient avatar/profile methods")
	}

	usr := User{ProfilePic: "u.png"}
	if usr.IsLoggedIn() {
		t.Fatalf("expected empty uid to be not logged in")
	}
	usr.UID = "user_1"
	if !usr.IsLoggedIn() {
		t.Fatalf("expected uid to indicate logged in")
	}
	if usr.ProfilePicPath() != "u.png" || usr.AvatarPic() != "u.png" {
		t.Fatalf("unexpected user avatar/profile methods")
	}
}

func TestUserAvatarPicEmptyWithoutProfilePic(t *testing.T) {
	usr := User{}
	if usr.ProfilePicPath() != "" || usr.AvatarPic() != "" {
		t.Fatalf("expected no avatar for a user without a profile pic, got %q", usr.AvatarPic())
	}
}

func TestModelBaseFieldErrorsHelpers(t *testing.T) {
	mb := &ModelBase{}

	if mb.FieldError("name") != "" {
		t.Fatalf("expected empty field error for unset key")
	}

	mb.SetFieldError("name", "required")
	if got := mb.FieldError("name"); got != "required" {
		t.Fatalf("expected field error to be stored, got %q", got)
	}

	errs := mb.FieldErrors()
	if errs["name"] != "required" {
		t.Fatalf("expected field errors map to include key")
	}
}

func TestAppointmentAndIdentityHelpers(t *testing.T) {
	if !AppointmentPending.IsValid() {
		t.Fatalf("expected pending status to be valid")
	}
	if AppointmentStatus("bogus").IsValid() {
		t.Fatalf("expected unknown status to be invalid")
	}

	a := Appointment{UID: "apnt_1", Token: "tok_1", Timezone: "Invalid/Zone", BookedAt: time.Now().UTC()}
	if got := a.LocalTimezone(); got != DefaultTimezone {
		t.Fatalf("expected default timezone fallback, got %q", got)
	}
	if !strings.Contains(a.ConfirmPath(), "/p/a/tok_1/confirm") {
		t.Fatalf("unexpected confirm path %q", a.ConfirmPath())
	}
	if !strings.Contains(a.CancelPath(), "/p/a/tok_1/cancel") {
		t.Fatalf("unexpected cancel path %q", a.CancelPath())
	}

	u := User{Name: "Jane Doe"}
	if got := u.Initials(); got != "JD" {
		t.Fatalf("expected user initials JD, got %q", got)
	}

	p := Patient{Name: "John Smith"}
	if got := p.Initials(); got != "JS" {
		t.Fatalf("expected patient initials JS, got %q", got)
	}

	c := Clinic{Name: "A"}
	if got := c.Initials(); got != "CL" {
		t.Fatalf("expected clinic fallback initials CL, got %q", got)
	}
}

func TestUserJSONOmitsSecrets(t *testing.T) {
	u := User{
		UID:                   "user_123",
		Email:                 "u@example.com",
		Password:              "hashed-password",
		ResetToken:            "reset-token-secret",
		ResetTokenExpiresAt:   time.Now(),
		ConfirmEmailToken:     "confirm-token-secret",
		ConfirmEmailExpiresAt: time.Now(),
	}

	for name, v := range map[string]any{"User": u, "PublicUser": u.Public()} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		for _, leak := range []string{"hashed-password", "reset-token-secret", "confirm-token-secret", "ResetTokenExpiresAt", "ConfirmEmailExpiresAt"} {
			if strings.Contains(string(b), leak) {
				t.Errorf("%s JSON leaks %q: %s", name, leak, b)
			}
		}
	}
}

func TestTokenJSONOmitted(t *testing.T) {
	for name, v := range map[string]any{
		"Appointment": Appointment{UID: "appt_123", Token: "appt-token-secret"},
	} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		if strings.Contains(string(b), "token-secret") {
			t.Errorf("%s JSON leaks its token: %s", name, b)
		}
	}
}

func TestUserPublic(t *testing.T) {
	now := time.Now()
	u := User{
		ID: 42, UID: "user_123", ExtID: "logto_1", Name: "Ana", Email: "ana@example.com",
		ProfilePic: "/p.png", Phone: "555", Timezone: "America/Mexico_City", Theme: "dark", Locale: "en-US",
		Role: UserRoleAdmin, CreatedAt: now, UpdatedAt: now,
	}

	want := PublicUser{
		UID: "user_123", ExtID: "logto_1", Name: "Ana", Email: "ana@example.com",
		ProfilePic: "/p.png", Phone: "555", Timezone: "America/Mexico_City", Theme: "dark", Locale: "en-US",
		Role: UserRoleAdmin, CreatedAt: now, UpdatedAt: now,
	}
	if got := u.Public(); got != want {
		t.Fatalf("Public() = %+v, want %+v", got, want)
	}
}

func TestParseAppointmentStatuses(t *testing.T) {
	tests := []struct {
		list string
		want []AppointmentStatus
	}{
		{"", []AppointmentStatus{}},
		{" , ", []AppointmentStatus{}},
		{"confirmed", []AppointmentStatus{AppointmentConfirmed}},
		{" confirmed, pending ,", []AppointmentStatus{AppointmentConfirmed, AppointmentPending}},
		{"junk", []AppointmentStatus{"junk"}},
	}

	for _, tt := range tests {
		if got := ParseAppointmentStatuses(tt.list); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseAppointmentStatuses(%q) = %v, want %v", tt.list, got, tt.want)
		}
	}
}

func TestSearchTermTooShortCountsCharacters(t *testing.T) {
	tests := []struct {
		term string
		want bool
	}{
		{"", false},
		{"ab", true},
		{"ñá", true},
		{"año", false},
		{"Ana", false},
	}
	for _, tt := range tests {
		if got := SearchTermTooShort(tt.term); got != tt.want {
			t.Errorf("SearchTermTooShort(%q) = %v, want %v", tt.term, got, tt.want)
		}
	}
}

func TestUserIsAdmin(t *testing.T) {
	if !(User{Role: UserRoleAdmin}).IsAdmin() {
		t.Fatal("expected an admin user to be admin")
	}
	if (User{Role: UserRoleUser}).IsAdmin() {
		t.Fatal("expected a regular user not to be admin")
	}
}

func TestRuntimeStatsHeapInUsePercent(t *testing.T) {
	if got := (RuntimeStats{AllocBytes: 25, SysBytes: 100}).HeapInUsePercent(); got != 25 {
		t.Fatalf("HeapInUsePercent() = %d, want 25", got)
	}
	if got := (RuntimeStats{AllocBytes: 5}).HeapInUsePercent(); got != 0 {
		t.Fatalf("HeapInUsePercent() with no OS memory = %d, want 0", got)
	}
}

func TestHealthReportFailingChecks(t *testing.T) {
	report := HealthReport{
		Livez:        true,
		Dependencies: []HealthDependency{{Name: "logto", OK: true}, {Name: "valkey"}},
	}

	if got := report.FailingChecks(); got != 3 {
		t.Fatalf("FailingChecks() = %d, want 3 (readyz, startupz, valkey)", got)
	}
}

func TestInitials(t *testing.T) {
	cases := []struct{ name, want string }{
		{"Ana Maria Lopez", "AM"},
		{"Ana", "A"},
		{"  Ana   Maria ", "AM"},
		{"Éva Ñandú", "ÉÑ"},
		{"", "XX"},
		{"   ", "XX"},
	}
	for _, tc := range cases {
		if got := initials(tc.name, "XX"); got != tc.want {
			t.Errorf("initials(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := (Patient{Name: " "}).Initials(); got != "PA" {
		t.Errorf("blank patient initials = %q, want PA", got)
	}
	if got := (User{Name: " "}).Initials(); got != "PA" {
		t.Errorf("blank user initials = %q, want PA", got)
	}
}

func TestIsDeletedIsFalseForZeroValues(t *testing.T) {
	if (Patient{}).IsDeleted() {
		t.Error("zero Patient reports deleted")
	}
	if (Clinic{}).IsDeleted() {
		t.Error("zero Clinic reports deleted")
	}
}

func TestAppointmentNotificationsEnabled(t *testing.T) {
	deleted := ant.DeletedAt{Valid: true}
	tests := []struct {
		name        string
		appointment bool
		patient     Patient
		want        bool
	}{
		{"neither", false, Patient{}, false},
		{"appointment only", true, Patient{}, true},
		{"patient only", false, Patient{EnableNotifications: true}, true},
		{"deleted patient", true, Patient{EnableNotifications: true, DeletedAt: deleted}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := Appointment{EnableNotifications: tt.appointment, Patient: &tt.patient}
			if got := a.NotificationsEnabled(); got != tt.want {
				t.Errorf("NotificationsEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSetFieldErrorsNamesEachFailedRule(t *testing.T) {
	err := fmt.Errorf("create patient: %w", errors.Join(
		&ant.ValidationError{Model: "Patient", Field: "Name", Err: errors.New("is required")},
		&ant.ValidationError{Model: "Appointment", Field: "BookedAt", Err: errors.New("is required")},
	))

	if got, want := ValidationMessage(err), "Name is required. Booked at is required"; got != want {
		t.Errorf("ValidationMessage() = %q, want %q", got, want)
	}
	patient := Patient{}
	patient.SetFieldErrors(err)
	if got := patient.FieldError("name"); got != "Name is required" {
		t.Errorf("name error = %q", got)
	}
	if got := patient.FieldError("bookedAt"); got != "Booked at is required" {
		t.Errorf("bookedAt error = %q", got)
	}

	for _, other := range []error{nil, errors.New("disk is full")} {
		patient := Patient{}
		patient.SetFieldErrors(other)
		if message := ValidationMessage(other); message != "" || len(patient.FieldErrors()) != 0 {
			t.Errorf("%v gives %q and %v, want neither", other, message, patient.FieldErrors())
		}
	}
}
