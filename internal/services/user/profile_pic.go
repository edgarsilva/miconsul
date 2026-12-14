package user

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3/log"
	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const usersKeyPrefix = "users/"

const uploadFailedMessage = "Profile saved, but the picture could not be uploaded, please try again"

const unsupportedPicMessage = "Unsupported picture type, use JPG or PNG"

// attachProfilePic stores upload as the user's new avatar, records the asset
// that describes it and stores its path on the user, the asset and the path
// together in one transaction. It returns the user's picture path: the new
// one, or the current one when upload is nil or attaching it failed. A failure
// is recorded on the span and returned.
func (s service) attachProfilePic(ctx context.Context, user models.User, upload *multipart.FileHeader) (string, error) {
	ctx, span := s.Trace(ctx, "user/attachProfilePic")
	defer span.End()

	span.SetAttributes(attribute.String("user.uid", user.UID))

	if upload == nil {
		return user.ProfilePic, nil
	}

	file, err := upload.Open()
	if err != nil {
		return user.ProfilePic, failSpan(span, fmt.Errorf("open uploaded picture: %w", err))
	}
	defer func() { _ = file.Close() }()

	pic, err := picture.Inspect(file, upload.Filename, upload.Size)
	if err != nil {
		return user.ProfilePic, failSpan(span, fmt.Errorf("check profile pic: %w", err))
	}

	asset, err := user.NewProfilePicAsset(pic.Ext)
	if err != nil {
		return user.ProfilePic, failSpan(span, fmt.Errorf("new profile pic asset: %w", err))
	}

	err = s.ObjectStore.Put(ctx, asset.Key, file, pic.Size, pic.ContentType)
	if err != nil {
		return user.ProfilePic, failSpan(span, fmt.Errorf("put profile pic: %w", err))
	}

	asset.ContentType = pic.ContentType
	asset.Size = pic.Size
	asset.Width = pic.Width
	asset.Height = pic.Height

	err = s.DB.Tx(ctx, func(tx *database.AppDB) error {
		err := tx.Assets.Insert(ctx, &asset)
		if err != nil {
			return fmt.Errorf("create asset: %w", err)
		}

		u := models.Users
		rowsAffected, err := tx.Users.
			Where(ant.Eq(&u.ID, user.ID)).
			Update(ctx, ant.Set(&u.ProfilePic, asset.URL()))
		if err != nil {
			return fmt.Errorf("update user profile pic: %w", err)
		}
		if rowsAffected != 1 {
			return ant.ErrNotFound
		}

		return nil
	})
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if deleteErr := s.ObjectStore.Delete(cleanupCtx, asset.Key); deleteErr != nil {
			span.RecordError(fmt.Errorf("delete uploaded profile pic: %w", deleteErr), trace.WithAttributes(attribute.String("object.key", asset.Key)))
		}
		return user.ProfilePic, failSpan(span, fmt.Errorf("record profile pic: %w", err))
	}

	return asset.URL(), nil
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

// failSpan records err on span, marks the span failed and returns err.
func failSpan(span trace.Span, err error) error {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())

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

// uploadFailureMessage returns the message for a picture that failed to attach:
// the unsupported type message when the file is not a JPEG or PNG image, and
// fallback otherwise.
func uploadFailureMessage(err error, fallback string) string {
	if errors.Is(err, picture.ErrUnsupportedType) {
		return unsupportedPicMessage
	}

	return fallback
}
