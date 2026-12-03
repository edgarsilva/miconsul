// Package picture knows what an uploaded JPEG or PNG picture is: its type,
// content type and pixel dimensions.
package picture

import (
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path/filepath"
	"strings"
)

var ErrUnsupportedType = errors.New("unsupported picture type")

// Accept lists the picture MIME types for the accept attribute of a file
// input. Phones offer the camera and gallery for them, and desktop pickers show
// every extension of these types.
const Accept = "image/jpeg,image/png"

var contentTypes = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".jpe":  "image/jpeg",
	".jfif": "image/jpeg",
	".png":  "image/png",
}

// Info describes a picture: the lowercase extension of its file name (".png"),
// its MIME type, size in bytes and pixel dimensions.
type Info struct {
	Ext         string
	ContentType string
	Size        int64
	Width       int
	Height      int
}

// Supported reports whether filename has a JPEG or PNG extension.
func Supported(filename string) bool {
	_, ok := contentTypes[ext(filename)]
	return ok
}

// Inspect reads the picture in file, named filename and size bytes long, and
// returns its Info. It leaves file rewound to the start. It returns
// ErrUnsupportedType when the extension is not a picture type or the content
// is not a JPEG or PNG image.
func Inspect(file io.ReadSeeker, filename string, size int64) (Info, error) {
	ext := ext(filename)
	contentType, ok := contentTypes[ext]
	if !ok {
		return Info{}, ErrUnsupportedType
	}

	cfg, _, err := image.DecodeConfig(file)
	if err != nil {
		return Info{}, fmt.Errorf("read picture dimensions: %w: %w", ErrUnsupportedType, err)
	}

	_, err = file.Seek(0, io.SeekStart)
	if err != nil {
		return Info{}, fmt.Errorf("rewind picture: %w", err)
	}

	return Info{Ext: ext, ContentType: contentType, Size: size, Width: cfg.Width, Height: cfg.Height}, nil
}

func ext(filename string) string {
	filename = strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/")
	return strings.ToLower(filepath.Ext(filepath.Base(filename)))
}
