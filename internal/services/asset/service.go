// Package asset serves the files kept in the object store.
package asset

import (
	"context"
	"errors"
	"fmt"

	"miconsul/internal/models"
	"miconsul/internal/server"

	"gorm.io/gorm"
)

type service struct {
	*server.Server
}

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("asset service requires a non-nil server")
	}

	return service{Server: s}, nil
}

// TakeAssetByKey returns the asset stored under key, or gorm.ErrRecordNotFound.
func (s service) TakeAssetByKey(ctx context.Context, key string) (models.Asset, error) {
	asset, err := gorm.G[models.Asset](s.DB.GormDB()).Where("key = ?", key).Take(ctx)
	if err != nil {
		return models.Asset{}, fmt.Errorf("take asset: %w", err)
	}

	return asset, nil
}

// CanViewAsset reports whether user may see the asset: a clinic or patient
// picture belongs to the signed-in owner of that record, and an avatar to its
// user or to an admin.
func (s service) CanViewAsset(ctx context.Context, user models.User, asset models.Asset) (bool, error) {
	db := s.DB.GormDB()

	var count int64
	var err error

	switch asset.OwnerType {
	case models.AssetOwnerClinic:
		count, err = gorm.G[models.Clinic](db).Where("id = ? AND user_id = ?", asset.OwnerID, user.ID).Count(ctx, "*")
	case models.AssetOwnerPatient:
		count, err = gorm.G[models.Patient](db).Where("id = ? AND user_id = ?", asset.OwnerID, user.ID).Count(ctx, "*")
	case models.AssetOwnerUser:
		if asset.OwnerID == user.ID || user.Role == models.UserRoleAdmin {
			return true, nil
		}
	}
	if err != nil {
		return false, fmt.Errorf("check asset owner: %w", err)
	}

	return count > 0, nil
}
