package patient

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/profilepic"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"gorm.io/gorm"
)

const patientsKeyPrefix = "patients/"

const unsupportedPicMessage = "Unsupported picture type, use JPG or PNG"

// hasUnsupportedProfilePic reports whether the request uploads a profilePic
// that is not a picture type.
func hasUnsupportedProfilePic(c fiber.Ctx) bool {
	upload, err := c.FormFile("profilePic")
	if err != nil || upload == nil {
		return false
	}

	return errors.Is(profilepic.CheckType(upload.Filename), profilepic.ErrUnsupportedType)
}

// PutProfilePic stores the uploaded profilePic in store under a random name
// and returns the asset that describes it, including the URL path that serves
// it.
func PutProfilePic(c fiber.Ctx, store objstore.Store, patient models.Patient) (models.Asset, error) {
	upload, err := c.FormFile("profilePic")
	if err != nil {
		return models.Asset{}, profilepic.FormFileError(err)
	}

	if patient.UID == "" {
		return models.Asset{}, errors.New("save profile pic without patient.UID")
	}

	filename, err := profilepic.RandomName(patient.UID+"_ppic_", upload.Filename)
	if err != nil {
		return models.Asset{}, fmt.Errorf("name profile pic: %w", err)
	}

	key := ProfilePicKey(filename)
	info, err := profilepic.Put(c.Context(), store, key, upload)
	if err != nil {
		return models.Asset{}, fmt.Errorf("save profile pic: %w", err)
	}

	return models.Asset{
		Key:         key,
		URLPath:     "/patients/" + patient.UID + "/profilepic/" + filename,
		ContentType: info.ContentType,
		Size:        info.Size,
		Width:       info.Width,
		Height:      info.Height,
		OwnerType:   models.AssetOwnerPatient,
		OwnerID:     patient.ID,
	}, nil
}

// attachPatientPic saves the uploaded profile picture and stores its path on
// the patient. It returns the patient's picture path: the new one, or the
// current one when nothing was uploaded or saving failed, which is recorded on
// the span and logged.
func (s service) attachPatientPic(c fiber.Ctx, userID uint, patient models.Patient) string {
	ctx, span := s.Trace(c.Context(), "patient/attachPic")
	defer span.End()

	span.SetAttributes(attribute.String("patient.uid", patient.UID))

	asset, err := PutProfilePic(c, s.ObjectStore, patient)
	if errors.Is(err, profilepic.ErrNotProvided) {
		return patient.ProfilePic
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "save profile pic failed")
		log.Errorf("save patient profile pic: %v", err)
		return patient.ProfilePic
	}

	err = s.DB.GormDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := gorm.G[models.Asset](tx, asset.UpsertOnKey()).Create(ctx, &asset)
		if err != nil {
			return fmt.Errorf("save asset: %w", err)
		}

		return s.updatePatientProfilePic(ctx, tx, userID, patient.UID, asset.URLPath)
	})
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "attach profile pic failed")
		log.Errorf("attach patient profile pic: %v", err)
		return patient.ProfilePic
	}

	s.deleteReplacedPic(ctx, patient, asset.URLPath)

	return asset.URLPath
}

// deleteReplacedPic deletes the patient's previous picture file after a new one
// is saved. Pictures that are not stored in the object store are kept.
func (s service) deleteReplacedPic(ctx context.Context, patient models.Patient, newPath string) {
	prefix := "/patients/" + patient.UID + "/profilepic/"
	if patient.ProfilePic == newPath || !strings.HasPrefix(patient.ProfilePic, prefix) {
		return
	}

	filename := strings.TrimPrefix(patient.ProfilePic, prefix)
	if !IsSafeProfilePicFilenameForPatient(patient.UID, filename) {
		return
	}

	key := ProfilePicKey(filename)

	_, err := gorm.G[models.Asset](s.DB.GormDB()).Where("key = ?", key).Delete(ctx)
	if err != nil {
		log.Errorf("remove replaced patient profile pic row: %v", err)
		return
	}

	err = s.ObjectStore.Delete(ctx, key)
	if err != nil {
		log.Errorf("remove replaced patient profile pic: %v", err)
	}
}

// ProfilePicKey returns the object key of a patient picture file.
func ProfilePicKey(filename string) string {
	return patientsKeyPrefix + filename
}

// IsSafeProfilePicFilenameForPatient reports whether filename is a safe
// picture name that belongs to patientID.
func IsSafeProfilePicFilenameForPatient(patientID, filename string) bool {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" || !profilepic.IsSafeFilename(filename) {
		return false
	}

	return strings.HasPrefix(filename, patientID+"_ppic_")
}
