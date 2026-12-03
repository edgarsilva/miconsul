package models

import (
	"testing"
)

func TestAssetBeforeCreateRequiresKey(t *testing.T) {
	asset := Asset{}
	if err := asset.BeforeCreate(nil); err == nil {
		t.Fatal("expected an asset without a key to fail")
	}
}

func TestNewProfilePicAssetKeyComesFromTheAssetUID(t *testing.T) {
	cases := []struct {
		name   string
		build  func() (Asset, error)
		folder string
		owner  string
		id     uint
	}{
		{"clinic", func() (Asset, error) { return Clinic{ID: 3}.NewProfilePicAsset(".png") }, "clinics/", AssetOwnerClinic, 3},
		{"patient", func() (Asset, error) { return Patient{ID: 4}.NewProfilePicAsset(".png") }, "patients/", AssetOwnerPatient, 4},
		{"user", func() (Asset, error) { return User{ID: 5}.NewProfilePicAsset(".png") }, "users/", AssetOwnerUser, 5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			asset, err := tc.build()
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if asset.UID == "" || asset.Key != tc.folder+asset.UID+".png" || asset.URL() != "/assets/"+asset.Key {
				t.Fatalf("unexpected asset %+v", asset)
			}
			if asset.OwnerType != tc.owner || asset.OwnerID != tc.id {
				t.Fatalf("unexpected owner %q %d", asset.OwnerType, asset.OwnerID)
			}
		})
	}
}

func TestNewProfilePicAssetRejectsBadInput(t *testing.T) {
	if _, err := (Clinic{}).NewProfilePicAsset(".png"); err == nil {
		t.Error("expected an owner without an ID to fail")
	}
	if _, err := (Clinic{ID: 1}).NewProfilePicAsset("png"); err == nil {
		t.Error("expected an extension without a dot to fail")
	}
	if _, err := newOwnedAsset("alien", 1, ".png"); err == nil {
		t.Error("expected an unknown owner type to fail")
	}
}

func TestAssetBeforeCreateKeepsTheUIDItHas(t *testing.T) {
	asset := Asset{UID: "abc", Key: "clinics/abc.png"}
	if err := asset.BeforeCreate(nil); err != nil || asset.UID != "abc" {
		t.Fatalf("UID = %q err=%v, want abc", asset.UID, err)
	}
}
