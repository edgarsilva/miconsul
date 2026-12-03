package patient

import (
	"context"
	"fmt"
	"mime/multipart"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"gorm.io/gorm"
)

const unsupportedPicMessage = "Unsupported picture type, use JPG or PNG"

// putProfilePic stores upload in store and returns the asset that describes it.
func putProfilePic(ctx context.Context, store objstore.Store, patient models.Patient, upload *multipart.FileHeader) (models.Asset, error) {
	file, err := upload.Open()
	if err != nil {
		return models.Asset{}, fmt.Errorf("open uploaded picture: %w", err)
	}
	defer func() { _ = file.Close() }()

	pic, err := picture.Inspect(file, upload.Filename, upload.Size)
	if err != nil {
		return models.Asset{}, fmt.Errorf("check profile pic: %w", err)
	}

	asset, err := patient.NewProfilePicAsset(pic.Ext)
	if err != nil {
		return models.Asset{}, fmt.Errorf("new profile pic asset: %w", err)
	}

	err = store.Put(ctx, asset.Key, file, pic.Size, pic.ContentType)
	if err != nil {
		return models.Asset{}, fmt.Errorf("save profile pic: %w", err)
	}

	asset.ContentType = pic.ContentType
	asset.Size = pic.Size
	asset.Width = pic.Width
	asset.Height = pic.Height

	return asset, nil
}

// attachProfilePic saves upload as the patient's profile picture and stores its
// path on the patient. It returns the patient's picture path: the new one, or the
// current one when upload is nil or saving failed, which is recorded on the
// span and logged.
func (s service) attachProfilePic(ctx context.Context, userID uint, patient models.Patient, upload *multipart.FileHeader) string {
	if upload == nil {
		return patient.ProfilePic
	}

	ctx, span := s.Trace(ctx, "patient/attachPic")
	defer span.End()

	span.SetAttributes(attribute.String("patient.uid", patient.UID))

	asset, err := putProfilePic(ctx, s.ObjectStore, patient, upload)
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
