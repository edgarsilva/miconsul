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
