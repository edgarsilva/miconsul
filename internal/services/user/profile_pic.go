package user

import (
	"context"
	"errors"
	"fmt"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/profilepic"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"gorm.io/gorm"
)

const usersKeyPrefix = "users/"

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

// PutProfilePic stores the uploaded profilePic in store as the user's avatar
// and returns the asset that describes it, including the URL path that serves
// it.
func PutProfilePic(c fiber.Ctx, store objstore.Store, user models.User) (models.Asset, error) {
	return putUpload(c, store, user, "_avatar", "/profile/avatar")
}

// PutProfilePicPreview stores the uploaded profilePic in store as the user's
// avatar preview and returns the asset that describes it, including the URL
// path that serves it.
func PutProfilePicPreview(c fiber.Ctx, store objstore.Store, user models.User) (models.Asset, error) {
	return putUpload(c, store, user, "_preview", "/profile/avatar/preview")
}

// ProfilePicKey returns the object key of a user picture file.
func ProfilePicKey(filename string) string {
	return usersKeyPrefix + filename
}

// deleteProfilePicFiles deletes the user's avatar and avatar preview.
func (s service) deleteProfilePicFiles(ctx context.Context, userUID string) {
	for _, suffix := range []string{"_avatar", "_preview"} {
		key := ProfilePicKey(userUID + suffix)

		_, err := gorm.G[models.Asset](s.DB.GormDB()).Where("key = ?", key).Delete(ctx)
		if err != nil {
			log.Errorf("remove user profile pic row: %v", err)
			continue
		}

		err = s.ObjectStore.Delete(ctx, key)
		if err != nil {
			log.Errorf("remove user profile pic file: %v", err)
		}
	}
}

func putUpload(c fiber.Ctx, store objstore.Store, user models.User, suffix, urlPath string) (models.Asset, error) {
	upload, err := c.FormFile("profilePic")
	if err != nil {
		return models.Asset{}, profilepic.FormFileError(err)
	}

	if user.UID == "" {
		return models.Asset{}, errors.New("save profile pic without user.UID")
	}

	err = profilepic.CheckType(upload.Filename)
	if err != nil {
		return models.Asset{}, fmt.Errorf("check profile pic: %w", err)
	}

	key := ProfilePicKey(user.UID + suffix)
	info, err := profilepic.Put(c.Context(), store, key, upload)
	if err != nil {
		return models.Asset{}, fmt.Errorf("save profile pic: %w", err)
	}

	return models.Asset{
		Key:         key,
		URLPath:     urlPath,
		ContentType: info.ContentType,
		Size:        info.Size,
		Width:       info.Width,
		Height:      info.Height,
		OwnerType:   models.AssetOwnerUser,
		OwnerID:     user.ID,
	}, nil
}
