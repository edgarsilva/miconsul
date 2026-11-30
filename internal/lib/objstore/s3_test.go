package objstore

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func newFakeS3(t *testing.T, handler http.HandlerFunc) *S3 {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	client, err := minio.New(strings.TrimPrefix(srv.URL, "http://"), &minio.Options{
		Creds:  credentials.NewStaticV4("access", "secret", ""),
		Region: "us-east-1",
	})
	if err != nil {
		t.Fatalf("minio.New: %v", err)
	}

	return &S3{client: client, bucket: "miconsul-test"}
}

func TestS3GetNeverSendsHead(t *testing.T) {
	var heads atomic.Int32
	body := "png-bytes"

	s := newFakeS3(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			heads.Add(1)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Last-Modified", "Mon, 30 Nov 2026 18:38:24 GMT")
		w.Header().Set("ETag", `"abc"`)
		_, _ = io.WriteString(w, body)
	})

	obj, err := s.Get(t.Context(), "clinics/a.png")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, err := io.ReadAll(obj.Body)
	if closeErr := obj.Body.Close(); closeErr != nil {
		t.Errorf("close body: %v", closeErr)
	}
	if err != nil || string(got) != body {
		t.Fatalf("body = %q, %v, want %q", got, err, body)
	}
	if obj.Size != int64(len(body)) || obj.ContentType != "image/png" || obj.ModTime.IsZero() {
		t.Errorf("metadata = size %d, type %q, modtime %v", obj.Size, obj.ContentType, obj.ModTime)
	}
	if n := heads.Load(); n != 0 {
		t.Errorf("Get sent %d HEAD requests, want 0", n)
	}
}

func TestS3GetSeparatesMissingFromDenied(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		code     string
		notFound bool
	}{
		{"missing key", http.StatusNotFound, "NoSuchKey", true},
		{"access denied", http.StatusForbidden, "AccessDenied", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newFakeS3(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `<?xml version="1.0"?><Error><Code>`+tc.code+`</Code><Message>m</Message></Error>`)
			})

			_, err := s.Get(t.Context(), "clinics/a.png")
			if err == nil {
				t.Fatal("Get succeeded, want an error")
			}
			if got := errors.Is(err, ErrNotFound); got != tc.notFound {
				t.Errorf("ErrNotFound = %v, want %v (err %v)", got, tc.notFound, err)
			}
		})
	}
}
