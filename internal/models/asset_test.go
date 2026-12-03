package models

import (
	"context"
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAssetUpsertOnKeyUpdatesTheRowWithTheSameKey(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "assets.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Asset{}); err != nil {
		t.Fatalf("automigrate asset: %v", err)
	}

	ctx := context.Background()
	asset := Asset{Key: "clinics/c1_ppic_ab.png", URLPath: "/clinics/c1/profilepic/c1_ppic_ab.png", ContentType: "image/png", Size: 10, Width: 4, Height: 3, OwnerType: AssetOwnerClinic, OwnerID: 1}

	if err := gorm.G[Asset](db, asset.UpsertOnKey()).Create(ctx, &asset); err != nil {
		t.Fatalf("create: %v", err)
	}
	first, err := gorm.G[Asset](db).Where("key = ?", asset.Key).Take(ctx)
	if err != nil || first.UID == "" || first.Width != 4 {
		t.Fatalf("unexpected first row %+v err=%v", first, err)
	}

	again := asset
	again.ID, again.Size, again.Width, again.Height = 0, 20, 8, 6
	if err := gorm.G[Asset](db, again.UpsertOnKey()).Create(ctx, &again); err != nil {
		t.Fatalf("create again: %v", err)
	}
	second, err := gorm.G[Asset](db).Where("key = ?", asset.Key).Take(ctx)
	if err != nil || second.ID != first.ID || second.UID != first.UID || second.Size != 20 || second.Width != 8 || second.Height != 6 {
		t.Fatalf("expected the same row updated, got %+v then %+v err=%v", first, second, err)
	}

	count, err := gorm.G[Asset](db).Count(ctx, "*")
	if err != nil || count != 1 {
		t.Fatalf("want one row, got %d err=%v", count, err)
	}
}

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
