// Package asset serves the files kept in the object store.
package asset

import (
	"context"
	"errors"
	"fmt"

	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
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

// TakeAssetByKey returns the asset stored under key, or ant.ErrNotFound.
func (s service) TakeAssetByKey(ctx context.Context, key string) (models.Asset, error) {
	a := ant.Fields[models.Asset]()
	asset, err := s.DB.Ant.Assets.Where(ant.Eq(&a.Key, key)).First(ctx)
	if err != nil {
		return models.Asset{}, fmt.Errorf("take asset: %w", err)
	}

	return *asset, nil
}

// CanViewAsset reports whether user may see the asset: a clinic or patient
// picture belongs to the signed-in owner of that record, and an avatar to its
// user or to an admin.
func (s service) CanViewAsset(ctx context.Context, user models.User, asset models.Asset) (bool, error) {
	var count int64
	var err error

	switch asset.OwnerType {
	case models.AssetOwnerClinic:
		c := ant.Fields[models.Clinic]()
		count, err = s.DB.Ant.Clinics.
			Where(ant.Eq(&c.ID, asset.OwnerID), ant.Eq(&c.UserID, user.ID), ant.IsNull(&c.DeletedAt)).
			Count(ctx)
	case models.AssetOwnerPatient:
		p := ant.Fields[models.Patient]()
		count, err = s.DB.Ant.Patients.
			Where(ant.Eq(&p.ID, asset.OwnerID), ant.Eq(&p.UserID, user.ID), ant.IsNull(&p.DeletedAt)).
			Count(ctx)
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
