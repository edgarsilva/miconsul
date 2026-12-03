package models

import (
	"errors"
	"strings"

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

	if a.UID == "" {
		a.UID = newUID()
	}

	return nil
}

// URL returns the path that serves the asset.
func (a Asset) URL() string {
	return "/assets/" + a.Key
}

var assetKeyPrefixes = map[string]string{
	AssetOwnerClinic:  "clinics/",
	AssetOwnerPatient: "patients/",
	AssetOwnerUser:    "users/",
}

// newOwnedAsset returns an asset for a file with the extension ext owned by
// the record ownerID of ownerType. Its key is the owner type's folder, the
// asset's own UID and ext, for example "clinics/06h3...tr.png".
func newOwnedAsset(ownerType string, ownerID uint, ext string) (Asset, error) {
	prefix, ok := assetKeyPrefixes[ownerType]
	if !ok {
		return Asset{}, errors.New("asset with unknown owner type")
	}

	if ownerID == 0 {
		return Asset{}, errors.New("asset without owner")
	}

	if !strings.HasPrefix(ext, ".") {
		return Asset{}, errors.New("asset extension must start with a dot")
	}

	uid := newUID()

	return Asset{UID: uid, Key: prefix + uid + ext, OwnerType: ownerType, OwnerID: ownerID}, nil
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
