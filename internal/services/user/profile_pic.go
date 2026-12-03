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

// PutProfilePic stores the uploaded profilePic in store as a new avatar of the
// user and returns the asset that describes it.
func PutProfilePic(c fiber.Ctx, store objstore.Store, user models.User) (models.Asset, error) {
	upload, err := c.FormFile("profilePic")
	if err != nil {
		return models.Asset{}, profilepic.FormFileError(err)
	}

	ext, err := profilepic.Ext(upload.Filename)
	if err != nil {
		return models.Asset{}, fmt.Errorf("check profile pic: %w", err)
	}

	asset, err := user.NewProfilePicAsset(ext)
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

// PutProfilePicPreview stores the uploaded profilePic in store as the user's
// avatar preview and returns the path that serves it.
func PutProfilePicPreview(c fiber.Ctx, store objstore.Store, user models.User) (string, error) {
	upload, err := c.FormFile("profilePic")
	if err != nil {
		return "", profilepic.FormFileError(err)
	}

	if user.UID == "" {
		return "", errors.New("save profile pic preview without user.UID")
	}

	err = profilepic.CheckType(upload.Filename)
	if err != nil {
		return "", fmt.Errorf("check profile pic: %w", err)
	}

	_, err = profilepic.Put(c.Context(), store, previewKey(user.UID), upload)
	if err != nil {
		return "", fmt.Errorf("save profile pic preview: %w", err)
	}

	return "/profile/avatar/preview", nil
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
