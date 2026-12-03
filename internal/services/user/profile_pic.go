package user

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/profilepic"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3/log"
)

const usersKeyPrefix = "users/"

const unsupportedPicMessage = "Unsupported picture type, use JPG or PNG"

// putProfilePic stores upload in store as a new avatar of the user and returns
// the asset that describes it.
func putProfilePic(ctx context.Context, store objstore.Store, user models.User, upload *multipart.FileHeader) (models.Asset, error) {
	ext, err := profilepic.Ext(upload.Filename)
	if err != nil {
		return models.Asset{}, fmt.Errorf("check profile pic: %w", err)
	}

	asset, err := user.NewProfilePicAsset(ext)
	if err != nil {
		return models.Asset{}, fmt.Errorf("new profile pic asset: %w", err)
	}

	info, err := profilepic.Put(ctx, store, asset.Key, upload)
	if err != nil {
		return models.Asset{}, fmt.Errorf("save profile pic: %w", err)
	}

	asset.ContentType = info.ContentType
	asset.Size = info.Size
	asset.Width = info.Width
	asset.Height = info.Height

	return asset, nil
}

// putProfilePicPreview stores upload in store as the user's avatar preview and
// returns the path that serves it.
func putProfilePicPreview(ctx context.Context, store objstore.Store, user models.User, upload *multipart.FileHeader) (string, error) {
	if user.UID == "" {
		return "", errors.New("save profile pic preview without user.UID")
	}

	err := profilepic.CheckType(upload.Filename)
	if err != nil {
		return "", fmt.Errorf("check profile pic: %w", err)
	}

	_, err = profilepic.Put(ctx, store, previewKey(user.UID), upload)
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
