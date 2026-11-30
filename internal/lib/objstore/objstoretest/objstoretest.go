// Package objstoretest provides object stores for tests.
package objstoretest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"

	"miconsul/internal/lib/objstore"
)

// Failing is a Store whose every operation returns Err.
type Failing struct {
	Err error
}

var _ objstore.Store = Failing{}

// Put returns f.Err.
func (f Failing) Put(context.Context, string, io.Reader, int64, string) error {
	return f.Err
}

// Open returns f.Err.
func (f Failing) Open(context.Context, string) (objstore.Object, error) {
	return objstore.Object{}, f.Err
}

// Delete returns f.Err.
func (f Failing) Delete(context.Context, string) error {
	return f.Err
}

// NewStore returns the store under test. Each call may share the backend but
// must be safe to use next to other stores from the same function.
type NewStore func(t *testing.T) objstore.Store

// Run runs the behavior every objstore.Store must have. Each case works under
// its own random key prefix and deletes what it created.
func Run(t *testing.T, newStore NewStore) {
	t.Helper()

	cases := []struct {
		name string
		run  func(t *testing.T, store objstore.Store, prefix string)
	}{
		{"PutOpenDelete", testPutOpenDelete},
		{"PutReplacesObject", testPutReplaces},
		{"OpenMissingIsNotFound", testOpenMissing},
		{"DeleteMissingIsNotAnError", testDeleteMissing},
		{"RejectsInvalidKeys", testInvalidKeys},
		{"ConcurrentUse", testConcurrentUse},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newStore(t)
			prefix := "contract/" + randomHex(t)
			t.Cleanup(func() { cleanup(t, store, prefix) })
			tc.run(t, store, prefix)
		})
	}
}

var cleanupKeys = []string{"a.png"}

func testPutOpenDelete(t *testing.T, store objstore.Store, prefix string) {
	ctx := t.Context()
	key := prefix + "/a.png"
	body := []byte("png-bytes")

	if err := store.Put(ctx, key, bytes.NewReader(body), int64(len(body)), "image/png"); err != nil {
		t.Fatalf("Put: %v", err)
	}

	obj, err := store.Open(ctx, key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := io.ReadAll(obj.Body)
	closeBody(t, obj)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Errorf("body = %q, want %q", got, body)
	}
	if obj.Size != int64(len(body)) {
		t.Errorf("Size = %d, want %d", obj.Size, len(body))
	}
	if obj.ContentType != "image/png" {
		t.Errorf("ContentType = %q, want image/png", obj.ContentType)
	}
	if obj.ModTime.IsZero() {
		t.Error("ModTime is zero")
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Open(ctx, key); !errors.Is(err, objstore.ErrNotFound) {
		t.Fatalf("Open after Delete = %v, want ErrNotFound", err)
	}
}

func testPutReplaces(t *testing.T, store objstore.Store, prefix string) {
	ctx := t.Context()
	key := prefix + "/a.png"

	for _, body := range []string{"first", "second version"} {
		if err := store.Put(ctx, key, bytes.NewReader([]byte(body)), int64(len(body)), "image/png"); err != nil {
			t.Fatalf("Put %q: %v", body, err)
		}
	}

	obj, err := store.Open(ctx, key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := io.ReadAll(obj.Body)
	closeBody(t, obj)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(got) != "second version" {
		t.Errorf("body = %q, want the second version", got)
	}
}

func testOpenMissing(t *testing.T, store objstore.Store, prefix string) {
	if _, err := store.Open(t.Context(), prefix+"/missing.png"); !errors.Is(err, objstore.ErrNotFound) {
		t.Fatalf("Open = %v, want ErrNotFound", err)
	}
}

func testDeleteMissing(t *testing.T, store objstore.Store, prefix string) {
	for range 2 {
		if err := store.Delete(t.Context(), prefix+"/missing.png"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
	}
}

func testInvalidKeys(t *testing.T, store objstore.Store, _ string) {
	ctx := t.Context()

	for _, key := range []string{"", "../escape.png", "Upper.png", "a//b.png", "/abs.png", ".hidden"} {
		err := store.Put(ctx, key, bytes.NewReader([]byte("x")), 1, "image/png")
		if !errors.Is(err, objstore.ErrInvalidKey) {
			t.Errorf("Put %q = %v, want ErrInvalidKey", key, err)
		}
		if _, err := store.Open(ctx, key); !errors.Is(err, objstore.ErrInvalidKey) {
			t.Errorf("Open %q = %v, want ErrInvalidKey", key, err)
		}
		if err := store.Delete(ctx, key); !errors.Is(err, objstore.ErrInvalidKey) {
			t.Errorf("Delete %q = %v, want ErrInvalidKey", key, err)
		}
	}
}

func testConcurrentUse(t *testing.T, store objstore.Store, prefix string) {
	var wg sync.WaitGroup
	errs := make(chan error, 8)

	for i := range 8 {
		wg.Go(func() {
			key := fmt.Sprintf("%s/c%d.png", prefix, i)
			body := []byte(fmt.Sprintf("body-%d", i))

			if err := store.Put(t.Context(), key, bytes.NewReader(body), int64(len(body)), "image/png"); err != nil {
				errs <- fmt.Errorf("put %s: %w", key, err)
				return
			}
			obj, err := store.Open(t.Context(), key)
			if err != nil {
				errs <- fmt.Errorf("open %s: %w", key, err)
				return
			}
			got, err := io.ReadAll(obj.Body)
			_ = obj.Body.Close()
			if err != nil || !bytes.Equal(got, body) {
				errs <- fmt.Errorf("read %s: %q, %v", key, got, err)
				return
			}
			if err := store.Delete(t.Context(), key); err != nil {
				errs <- fmt.Errorf("delete %s: %w", key, err)
			}
		})
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func cleanup(t *testing.T, store objstore.Store, prefix string) {
	t.Helper()

	for _, name := range cleanupKeys {
		if err := store.Delete(context.Background(), prefix+"/"+name); err != nil {
			t.Errorf("cleanup %s: %v", name, err)
		}
	}
}

func closeBody(t *testing.T, obj objstore.Object) {
	t.Helper()

	if err := obj.Body.Close(); err != nil {
		t.Errorf("close object body: %v", err)
	}
}

func randomHex(t *testing.T) string {
	t.Helper()

	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random prefix: %v", err)
	}

	return hex.EncodeToString(b)
}
