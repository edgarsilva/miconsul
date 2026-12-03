package patient

import (
	"errors"
	"fmt"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/profilepic"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"gorm.io/gorm"
)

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

// PutProfilePic stores the uploaded profilePic in store and returns the asset
// that describes it.
func PutProfilePic(c fiber.Ctx, store objstore.Store, patient models.Patient) (models.Asset, error) {
	upload, err := c.FormFile("profilePic")
	if err != nil {
		return models.Asset{}, profilepic.FormFileError(err)
	}

	ext, err := profilepic.Ext(upload.Filename)
	if err != nil {
		return models.Asset{}, fmt.Errorf("check profile pic: %w", err)
	}

	asset, err := patient.NewProfilePicAsset(ext)
	if err != nil {
		return models.Asset{}, fmt.Errorf("new profile pic asset: %w", err)
	}

	info, err := profilepic.Put(c.Context(), store, asset.Key, upload)
	if err != nil {
		return models.Asset{}, fmt.Errorf("save profile pic: %w", err)
	}

	asset.ContentType = info.ContentType
	asset.Size = info.Size
	asset.Width = info.Width
	asset.Height = info.Height

	return asset, nil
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
		err := gorm.G[models.Asset](tx).Create(ctx, &asset)
		if err != nil {
			return fmt.Errorf("save asset: %w", err)
		}

		return s.updatePatientProfilePic(ctx, tx, userID, patient.UID, asset.URL())
	})
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "attach profile pic failed")
		log.Errorf("attach patient profile pic: %v", err)
		return patient.ProfilePic
	}

	return asset.URL()
}
