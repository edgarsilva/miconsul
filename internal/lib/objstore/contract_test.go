package objstore_test

import (
	"os"
	"testing"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/objstore/objstoretest"
)

func TestDiskContract(t *testing.T) {
	objstoretest.Run(t, func(t *testing.T) objstore.Store {
		d, err := objstore.NewDisk(t.TempDir())
		if err != nil {
			t.Fatalf("NewDisk: %v", err)
		}
		t.Cleanup(func() {
			if err := d.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})

		return d
	})
}

// TestS3Contract runs against a live S3-compatible service. It is skipped
// unless OBJECT_STORE_S3_TEST=1 and the S3_* variables are set.
func TestS3Contract(t *testing.T) {
	if os.Getenv("OBJECT_STORE_S3_TEST") != "1" {
		t.Skip("set OBJECT_STORE_S3_TEST=1 and the S3_* variables to run against a live S3 service")
	}

	cfg := objstore.S3Config{
		Endpoint:  os.Getenv("S3_ENDPOINT"),
		AccessKey: os.Getenv("S3_ACCESS_KEY"),
		SecretKey: os.Getenv("S3_SECRET_KEY"),
		Region:    os.Getenv("S3_REGION"),
		Bucket:    os.Getenv("S3_BUCKET"),
		UseSSL:    os.Getenv("S3_USE_SSL") == "true",
	}

	objstoretest.Run(t, func(t *testing.T) objstore.Store {
		s, err := objstore.NewS3(t.Context(), cfg)
		if err != nil {
			t.Fatalf("NewS3: %v", err)
		}

		return s
	})
}
