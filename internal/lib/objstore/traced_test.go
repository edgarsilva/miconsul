package objstore_test

import (
	"bytes"
	"errors"
	"testing"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/objstore/objstoretest"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func newRecorder() (*tracetest.SpanRecorder, *sdktrace.TracerProvider) {
	recorder := tracetest.NewSpanRecorder()
	return recorder, sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
}

func TestTracedContract(t *testing.T) {
	_, tp := newRecorder()

	objstoretest.Run(t, func(t *testing.T) objstore.Store {
		d, err := objstore.NewDisk(t.TempDir())
		if err != nil {
			t.Fatalf("NewDisk: %v", err)
		}
		t.Cleanup(func() { _ = d.Close() })

		return objstore.Traced(d, tp.Tracer("test"))
	})
}

func TestTracedRecordsOneSpanPerCall(t *testing.T) {
	recorder, tp := newRecorder()
	d, err := objstore.NewDisk(t.TempDir())
	if err != nil {
		t.Fatalf("NewDisk: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })

	store := objstore.Traced(d, tp.Tracer("test"))
	body := []byte("hello")

	if err := store.Put(t.Context(), "users/a.png", bytes.NewReader(body), int64(len(body)), "image/png"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	obj, err := store.Get(t.Context(), "users/a.png")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	_ = obj.Body.Close()
	if err := store.Delete(t.Context(), "users/a.png"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	spans := recorder.Ended()
	want := []string{"objstore/Put", "objstore/Get", "objstore/Delete"}
	if len(spans) != len(want) {
		t.Fatalf("spans = %d, want %d", len(spans), len(want))
	}
	for i, name := range want {
		if spans[i].Name() != name {
			t.Fatalf("span %d = %q, want %q", i, spans[i].Name(), name)
		}
		if spans[i].Status().Code == codes.Error {
			t.Fatalf("span %q has an error status", name)
		}
	}

	attrs := spans[0].Attributes()
	if !hasAttr(attrs, "file.path", "users/a.png") || !hasInt(attrs, "file.size", int64(len(body))) {
		t.Fatalf("Put attributes = %v", attrs)
	}
}

func TestTracedMarksFailuresButNotMissingObjects(t *testing.T) {
	recorder, tp := newRecorder()
	boom := errors.New("store down")

	failing := objstore.Traced(objstoretest.Failing{Err: boom}, tp.Tracer("test"))
	if err := failing.Put(t.Context(), "a", bytes.NewReader(nil), 0, "x"); !errors.Is(err, boom) {
		t.Fatalf("Put err = %v, want %v", err, boom)
	}

	missing := objstore.Traced(objstoretest.Failing{Err: objstore.ErrNotFound}, tp.Tracer("test"))
	if _, err := missing.Get(t.Context(), "a"); !errors.Is(err, objstore.ErrNotFound) {
		t.Fatalf("Get err = %v, want ErrNotFound", err)
	}

	spans := recorder.Ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	if spans[0].Status().Code != codes.Error {
		t.Fatalf("failed Put status = %v, want error", spans[0].Status().Code)
	}
	if spans[1].Status().Code == codes.Error {
		t.Fatalf("a missing object must not mark the Get span as an error")
	}
}

func hasAttr(attrs []attribute.KeyValue, key, value string) bool {
	for _, a := range attrs {
		if string(a.Key) == key && a.Value.AsString() == value {
			return true
		}
	}

	return false
}

func hasInt(attrs []attribute.KeyValue, key string, value int64) bool {
	for _, a := range attrs {
		if string(a.Key) == key && a.Value.AsInt64() == value {
			return true
		}
	}

	return false
}
