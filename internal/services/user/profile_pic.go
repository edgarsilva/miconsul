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

var errNoUpload = errors.New("no uploaded picture")

const usersKeyPrefix = "users/"

const unsupportedPicMessage = "Unsupported picture type, use JPG or PNG"

// uploadProfilePic stores upload as the user's new avatar and records the asset
// that describes it. It returns errNoUpload when upload is nil.
func (s service) uploadProfilePic(ctx context.Context, user models.User, upload *multipart.FileHeader) (models.Asset, error) {
	if upload == nil {
		return models.Asset{}, errNoUpload
	}

	avatar, err := s.putProfilePicFile(ctx, user, upload)
	if err != nil {
		return models.Asset{}, fmt.Errorf("put profile pic file: %w", err)
	}

	err = gorm.G[models.Asset](s.DB.GormDB()).Create(ctx, &avatar)
	if err != nil {
		return models.Asset{}, fmt.Errorf("create asset: %w", err)
	}

	return avatar, nil
}

// putProfilePicFile stores upload as a new avatar file of the user and returns
// the asset that describes it. The asset is not saved: the caller records it. A
// failure is recorded on the span and logged.
func (s service) putProfilePicFile(ctx context.Context, user models.User, upload *multipart.FileHeader) (models.Asset, error) {
	ctx, span := s.Trace(ctx, "user/putProfilePicFile")
	defer span.End()

	span.SetAttributes(attribute.String("user.uid", user.UID))

	asset, err := putProfilePic(ctx, s.ObjectStore, user, upload)
	if err != nil {
		return models.Asset{}, recordPutError(span, err)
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

// recordPutError records err on span, logs it and returns it.
func recordPutError(span trace.Span, err error) error {
	span.RecordError(err)
	span.SetStatus(codes.Error, "put profile pic failed")
	log.Errorf("put user profile pic: %v", err)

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
