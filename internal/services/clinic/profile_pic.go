package clinic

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
func putProfilePic(ctx context.Context, store objstore.Store, clinic models.Clinic, upload *multipart.FileHeader) (models.Asset, error) {
	file, err := upload.Open()
	if err != nil {
		return models.Asset{}, fmt.Errorf("open uploaded picture: %w", err)
	}
	defer func() { _ = file.Close() }()

	pic, err := picture.Inspect(file, upload.Filename, upload.Size)
	if err != nil {
		return models.Asset{}, fmt.Errorf("check profile pic: %w", err)
	}

	asset, err := clinic.NewProfilePicAsset(pic.Ext)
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

// attachProfilePic saves upload as the clinic's profile picture and stores its
// path on the clinic. It returns the clinic's picture path: the new one, or the
// current one when upload is nil or saving failed, which is recorded on the
// span and logged.
func (s service) attachProfilePic(ctx context.Context, userID uint, clinic models.Clinic, upload *multipart.FileHeader) string {
	if upload == nil {
		return clinic.ProfilePic
	}

	ctx, span := s.Trace(ctx, "clinic/attachPic")
	defer span.End()

	span.SetAttributes(attribute.String("clinic.uid", clinic.UID))

	asset, err := putProfilePic(ctx, s.ObjectStore, clinic, upload)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "save profile pic failed")
		log.Errorf("save clinic profile pic: %v", err)
		return clinic.ProfilePic
	}

	err = s.DB.GormDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := gorm.G[models.Asset](tx).Create(ctx, &asset)
		if err != nil {
			return fmt.Errorf("save asset: %w", err)
		}

		return s.updateClinicProfilePic(ctx, tx, userID, clinic.UID, asset.URL())
	})
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "attach profile pic failed")
		log.Errorf("attach clinic profile pic: %v", err)
		return clinic.ProfilePic
	}

	return asset.URL()
}
