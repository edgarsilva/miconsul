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
