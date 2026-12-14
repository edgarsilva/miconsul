package models

import (
	"errors"
	"strings"

	"github.com/skudra-go/ant"
)

const (
	AssetOwnerClinic  = "clinic"
	AssetOwnerPatient = "patient"
	AssetOwnerUser    = "user"
)

// Asset describes a file kept in the object store: where it lives, what it is
// and which record owns it.
type Asset struct {
	ID          uint
	UID         string
	Key         string
	ContentType string
	Size        int64
	Width       int
	Height      int
	OwnerType   string
	OwnerID     uint
	ModelBase
}

// Assets is the field probe of Asset: its field addresses name the columns of Asset.
var Assets = ant.Fields[Asset]()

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

	uid := NewUID()

	return Asset{UID: uid, Key: prefix + uid + ext, OwnerType: ownerType, OwnerID: ownerID}, nil
}
