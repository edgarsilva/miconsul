package server

import (
	"testing"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
)

func TestNewObjectStoreDisk(t *testing.T) {
	env := &appenv.Env{ObjectStoreBackend: appenv.ObjectStoreBackendDisk, AssetsDir: t.TempDir()}

	store, err := NewObjectStore(t.Context(), env)
	if err != nil {
		t.Fatalf("NewObjectStore: %v", err)
	}
	if _, ok := store.(*objstore.Disk); !ok {
		t.Fatalf("expected a *objstore.Disk, got %T", store)
	}
}

func TestNewObjectStoreDiskRequiresAssetsDir(t *testing.T) {
	env := &appenv.Env{ObjectStoreBackend: appenv.ObjectStoreBackendDisk}

	store, err := NewObjectStore(t.Context(), env)
	if err == nil || store != nil {
		t.Fatalf("expected an error and no store, got %v, %v", store, err)
	}
}

func TestNewObjectStoreS3FailsWhenUnreachable(t *testing.T) {
	env := &appenv.Env{
		ObjectStoreBackend: appenv.ObjectStoreBackendS3,
		S3Endpoint:         "127.0.0.1:1",
		S3AccessKey:        "access",
		S3SecretKey:        "secret",
		S3Bucket:           "miconsul-test",
	}

	store, err := NewObjectStore(t.Context(), env)
	if err == nil || store != nil {
		t.Fatalf("expected an error and no store, got %v, %v", store, err)
	}
}

func TestNewObjectStoreRejectsUnknownBackend(t *testing.T) {
	for _, backend := range []string{"", "ftp"} {
		env := &appenv.Env{ObjectStoreBackend: backend, AssetsDir: t.TempDir()}

		if store, err := NewObjectStore(t.Context(), env); err == nil || store != nil {
			t.Fatalf("backend %q: expected an error and no store, got %v, %v", backend, store, err)
		}
	}
}

func TestNewObjectStoreRequiresEnv(t *testing.T) {
	if store, err := NewObjectStore(t.Context(), nil); err == nil || store != nil {
		t.Fatalf("expected an error and no store, got %v, %v", store, err)
	}
}

func TestWithObjectStoreRejectsNil(t *testing.T) {
	if err := WithObjectStore(nil)(&Server{}); err == nil {
		t.Fatal("expected an error for a nil store")
	}
}
