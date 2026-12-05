package objstore

import (
	"context"
	"errors"
	"io"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type traced struct {
	store  Store
	tracer trace.Tracer
}

// Traced returns a Store that runs every Put, Get and Delete of store in its
// own span on tracer. The span carries the object key as file.path and, for
// Put, the byte count as file.size. A Get of a missing key is not an error.
func Traced(store Store, tracer trace.Tracer) Store {
	return traced{store: store, tracer: tracer}
}

// Put stores the object in a span named objstore/Put.
func (t traced) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	ctx, span := t.tracer.Start(ctx, "objstore/Put", trace.WithAttributes(
		attribute.String("file.path", key),
		attribute.Int64("file.size", size),
	))
	defer span.End()

	err := t.store.Put(ctx, key, body, size, contentType)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "put failed")
	}

	return err
}

// Get returns the object in a span named objstore/Get. The span ends when Get
// returns, not when the caller finishes reading the body.
func (t traced) Get(ctx context.Context, key string) (Object, error) {
	ctx, span := t.tracer.Start(ctx, "objstore/Get", trace.WithAttributes(
		attribute.String("file.path", key),
	))
	defer span.End()

	obj, err := t.store.Get(ctx, key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		span.RecordError(err)
		span.SetStatus(codes.Error, "get failed")
	}

	return obj, err
}

// Delete removes the object in a span named objstore/Delete.
func (t traced) Delete(ctx context.Context, key string) error {
	ctx, span := t.tracer.Start(ctx, "objstore/Delete", trace.WithAttributes(
		attribute.String("file.path", key),
	))
	defer span.End()

	err := t.store.Delete(ctx, key)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "delete failed")
	}

	return err
}
