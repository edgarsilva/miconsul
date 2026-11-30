package server

import (
	"context"
	"errors"
	"fmt"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
)

// NewObjectStore returns the object store for env.ObjectStoreBackend: files under
// env.AssetsDir for disk, the bucket env.S3Bucket for s3.
func NewObjectStore(ctx context.Context, env *appenv.Env) (objstore.Store, error) {
	if env == nil {
		return nil, errors.New("environment config is required")
	}

	switch env.ObjectStoreBackend {
	case appenv.ObjectStoreBackendDisk:
		store, err := objstore.NewDisk(env.AssetsDir)
		if err != nil {
			return nil, fmt.Errorf("create disk object store: %w", err)
		}

		return store, nil
	case appenv.ObjectStoreBackendS3:
		store, err := objstore.NewS3(ctx, objstore.S3Config{
			Endpoint:  env.S3Endpoint,
			AccessKey: env.S3AccessKey,
			SecretKey: env.S3SecretKey,
			Region:    env.S3Region,
			Bucket:    env.S3Bucket,
			UseSSL:    env.S3UseSSL,
		})
		if err != nil {
			return nil, fmt.Errorf("create s3 object store: %w", err)
		}

		return store, nil
	default:
		return nil, fmt.Errorf("unknown object store backend %q", env.ObjectStoreBackend)
	}
}
