package objstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

var _ Store = (*S3)(nil)

const (
	s3CodeNoSuchKey             = "NoSuchKey"
	s3CodeBucketAlreadyOwnedYou = "BucketAlreadyOwnedByYou"
	s3BucketTimeout             = 15 * time.Second
)

// S3Config holds the settings of an S3-compatible store.
type S3Config struct {
	// Endpoint is host or host:port, without a scheme.
	Endpoint  string
	AccessKey string
	SecretKey string
	Region    string
	Bucket    string
	// UseSSL makes the client speak TLS to Endpoint.
	UseSSL bool
}

// S3 is a Store that keeps objects in a bucket of an S3-compatible service.
// It is safe for concurrent use.
type S3 struct {
	client *minio.Client
	bucket string
}

// NewS3 returns an S3 store for cfg.Bucket and creates the bucket when it does
// not exist. The bucket check is bounded by a timeout.
func NewS3(ctx context.Context, cfg S3Config) (*S3, error) {
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("create s3 client: %w", err)
	}

	s := &S3{client: client, bucket: cfg.Bucket}

	ctx, cancel := context.WithTimeout(ctx, s3BucketTimeout)
	defer cancel()

	if err := s.ensureBucket(ctx, cfg.Region); err != nil {
		return nil, err
	}

	return s, nil
}

// Put uploads size bytes from body under key with the given content type,
// replacing any object already there.
func (s *S3) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	if !ValidKey(key) {
		return ErrInvalidKey
	}

	opts := minio.PutObjectOptions{ContentType: contentType}
	if _, err := s.client.PutObject(ctx, s.bucket, key, body, size, opts); err != nil {
		return fmt.Errorf("put object: %w", err)
	}

	return nil
}

// Get returns the object for key with one GET request; its metadata comes
// from the response headers, so no HEAD request is made. Only a missing key is
// ErrNotFound; any other failure, access denied included, is returned wrapped.
func (s *S3) Get(ctx context.Context, key string) (Object, error) {
	if !ValidKey(key) {
		return Object{}, ErrInvalidKey
	}

	body, info, _, err := s.core().GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if s3ErrorCode(err) == s3CodeNoSuchKey {
		return Object{}, ErrNotFound
	}
	if err != nil {
		return Object{}, fmt.Errorf("get object: %w", err)
	}

	return Object{
		Body:        body,
		Size:        info.Size,
		ModTime:     info.LastModified,
		ContentType: info.ContentType,
	}, nil
}

// Delete removes the object for key. A missing object is not an error.
func (s *S3) Delete(ctx context.Context, key string) error {
	if !ValidKey(key) {
		return ErrInvalidKey
	}

	err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
	if err != nil && s3ErrorCode(err) != s3CodeNoSuchKey {
		return fmt.Errorf("delete object: %w", err)
	}

	return nil
}

// core returns the low-level client over the same connection. Its GetObject
// returns the body and the object's metadata from one GET request.
func (s *S3) core() *minio.Core {
	return &minio.Core{Client: s.client}
}

func (s *S3) ensureBucket(ctx context.Context, region string) error {
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("check bucket: %w", err)
	}
	if exists {
		return nil
	}

	err = s.client.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{Region: region})
	if err != nil && s3ErrorCode(err) != s3CodeBucketAlreadyOwnedYou {
		return fmt.Errorf("create bucket: %w", err)
	}

	return nil
}

func s3ErrorCode(err error) string {
	if resp, ok := errors.AsType[minio.ErrorResponse](err); ok {
		return resp.Code
	}

	return ""
}
