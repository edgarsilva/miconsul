package clinic

import (
	"testing"

	"miconsul/internal/models"
)

func TestNormalizeClinicWriteInput(t *testing.T) {
	t.Run("nil clinic returns error", func(t *testing.T) {
		if err := normalizeClinic(nil); err == nil {
			t.Fatalf("expected nil clinic to fail")
		}
	})

	t.Run("trims and normalizes fields", func(t *testing.T) {
		clinic := &models.Clinic{
			Name:  "  Clinic Name  ",
			Email: "  MIXED@Example.COM  ",
			Phone: "  +12345  ",
		}

		if err := normalizeClinic(clinic); err != nil {
			t.Fatalf("expected normalized input to pass: %v", err)
		}
		if clinic.Name != "Clinic Name" {
			t.Fatalf("expected trimmed name, got %q", clinic.Name)
		}
		if clinic.Email != "mixed@example.com" {
			t.Fatalf("expected normalized email, got %q", clinic.Email)
		}
		if clinic.Phone != "+12345" {
			t.Fatalf("expected trimmed phone, got %q", clinic.Phone)
		}
	})
}

func TestNewServiceNilServer(t *testing.T) {
	_, err := NewService(nil)
	if err == nil {
		t.Fatalf("expected nil server to fail")
	}
}
