package models

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AssetOwnerClinic  = "clinic"
	AssetOwnerPatient = "patient"
	AssetOwnerUser    = "user"
)

// Asset describes a file kept in the object store: where it lives, what it is
// and which record owns it.
type Asset struct {
	ID          uint   `gorm:"primaryKey"`
	UID         string `gorm:"uniqueIndex;default:null;not null"`
	Key         string `gorm:"uniqueIndex;default:null;not null"`
	URLPath     string `gorm:"default:null;not null"`
	ContentType string `gorm:"default:null;not null"`
	Size        int64
	Width       int
	Height      int
	OwnerType   string `gorm:"index:idx_assets_owner;default:null;not null"`
	OwnerID     uint   `gorm:"index:idx_assets_owner;default:null;not null"`
	ModelBase
}

func (a *Asset) BeforeCreate(tx *gorm.DB) error {
	if a.Key == "" {
		return errors.New("asset without key")
	}

	a.UID = newUID()
	return nil
}

// UpsertOnKey returns the clause that makes Create update the row that has the
// same key instead of failing.
func (Asset) UpsertOnKey() clause.OnConflict {
	return clause.OnConflict{
		Columns: []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"url_path", "content_type", "size", "width", "height", "owner_type", "owner_id", "updated_at",
		}),
	}
}
