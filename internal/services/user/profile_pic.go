package user

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"
)

const usersKeyPrefix = "users/"

const unsupportedPicMessage = "Unsupported picture type, use JPG or PNG"

// createProfilePicAsset stores upload as a new avatar of the user and records
// it in the assets table. It returns the asset. A failure is recorded on the
// span and logged.
func (s service) createProfilePicAsset(ctx context.Context, user models.User, upload *multipart.FileHeader) (models.Asset, error) {
	ctx, span := s.Trace(ctx, "user/attachPic")
	defer span.End()

	span.SetAttributes(attribute.String("user.uid", user.UID))

	asset, err := putProfilePic(ctx, s.ObjectStore, user, upload)
	if err != nil {
		return models.Asset{}, recordAttachError(span, err)
	}

	err = gorm.G[models.Asset](s.DB.GormDB()).Create(ctx, &asset)
	if err != nil {
		return models.Asset{}, recordAttachError(span, fmt.Errorf("save asset: %w", err))
	}

	return asset, nil
}

// putProfilePic stores upload in store as a new avatar of the user and returns
// the asset that describes it.
func putProfilePic(ctx context.Context, store objstore.Store, user models.User, upload *multipart.FileHeader) (models.Asset, error) {
	file, err := upload.Open()
	if err != nil {
		return models.Asset{}, fmt.Errorf("open uploaded picture: %w", err)
	}
	defer func() { _ = file.Close() }()

	pic, err := picture.Inspect(file, upload.Filename, upload.Size)
	if err != nil {
		return models.Asset{}, fmt.Errorf("check profile pic: %w", err)
	}

	asset, err := user.NewProfilePicAsset(pic.Ext)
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

// putProfilePicPreview stores upload in store as the user's avatar preview and
// returns the path that serves it.
func putProfilePicPreview(ctx context.Context, store objstore.Store, user models.User, upload *multipart.FileHeader) (string, error) {
	if user.UID == "" {
		return "", errors.New("save profile pic preview without user.UID")
	}

	file, err := upload.Open()
	if err != nil {
		return "", fmt.Errorf("open uploaded picture: %w", err)
	}
	defer func() { _ = file.Close() }()

	pic, err := picture.Inspect(file, upload.Filename, upload.Size)
	if err != nil {
		return "", fmt.Errorf("check profile pic: %w", err)
	}

	err = store.Put(ctx, previewKey(user.UID), file, pic.Size, pic.ContentType)
	if err != nil {
		return "", fmt.Errorf("save profile pic preview: %w", err)
	}

	return "/profile/avatar/preview", nil
}

// recordAttachError records err on span, logs it and returns it.
func recordAttachError(span trace.Span, err error) error {
	span.RecordError(err)
	span.SetStatus(codes.Error, "attach profile pic failed")
	log.Errorf("attach user profile pic: %v", err)

	return err
}

// previewKey returns the object key of the user's avatar preview.
func previewKey(userUID string) string {
	return usersKeyPrefix + userUID + "_preview"
}

// deleteProfilePicPreview deletes the user's avatar preview.
func (s service) deleteProfilePicPreview(ctx context.Context, userUID string) {
	err := s.ObjectStore.Delete(ctx, previewKey(userUID))
	if err != nil {
		log.Errorf("remove user profile pic preview: %v", err)
	}
}
