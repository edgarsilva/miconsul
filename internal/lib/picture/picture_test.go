package picture

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
)

func TestSupported(t *testing.T) {
	for _, name := range []string{"me.png", `C:\pics\Me.PNG`, "Me.JPEG", "a.b.jpg", "me.jpe", "me.jfif"} {
		if !Supported(name) {
			t.Fatalf("Supported(%q) = false, want true", name)
		}
	}

	for _, name := range []string{"", "..", "photo", "x.exe", "me.gif", "me.webp", "me.heic", "me.png.exe", "a.png/../b.php"} {
		if Supported(name) {
			t.Fatalf("Supported(%q) = true, want false", name)
		}
	}
}

func TestAcceptListsEveryAllowedType(t *testing.T) {
	accepted := map[string]bool{}
	for mimeType := range strings.SplitSeq(Accept, ",") {
		accepted[mimeType] = false
	}
	for ext, mimeType := range contentTypes {
		if _, ok := accepted[mimeType]; !ok {
			t.Fatalf("allowed extension %q is %s, which Accept does not list", ext, mimeType)
		}
		accepted[mimeType] = true
	}
	for mimeType, used := range accepted {
		if !used {
			t.Fatalf("Accept lists %s, but no allowed extension has that type", mimeType)
		}
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestInspectReturnsTypeSizeAndDimensions(t *testing.T) {
	jpg := jpegBytes(t, 40, 30)
	cases := []struct {
		name     string
		filename string
		body     []byte
		want     Info
	}{
		{"jpeg", `C:\pics\Me.JPG`, jpg, Info{Ext: ".jpg", ContentType: "image/jpeg", Size: int64(len(jpg)), Width: 40, Height: 30}},
		{"png", "Logo.PNG", pngBytes(t, 6, 3), Info{Ext: ".png", ContentType: "image/png", Width: 6, Height: 3}},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if tt.want.Size == 0 {
				tt.want.Size = int64(len(tt.body))
			}

			got, err := Inspect(bytes.NewReader(tt.body), tt.filename, int64(len(tt.body)))
			if err != nil {
				t.Fatalf("Inspect: %v", err)
			}
			if got != tt.want {
				t.Fatalf("info = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestInspectRewindsTheFile(t *testing.T) {
	body := pngBytes(t, 2, 2)
	file := bytes.NewReader(body)

	if _, err := Inspect(file, "me.png", int64(len(body))); err != nil {
		t.Fatalf("Inspect: %v", err)
	}

	rest, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(rest, body) {
		t.Fatalf("file not rewound: read %d of %d bytes, %v", len(rest), len(body), err)
	}
}

func TestInspectRejectsUnsupportedTypeAndContent(t *testing.T) {
	cases := map[string][]byte{
		"x.exe":  pngBytes(t, 2, 2),
		"x.webp": pngBytes(t, 2, 2),
		"x.png":  []byte("not an image"),
	}

	for filename, body := range cases {
		_, err := Inspect(bytes.NewReader(body), filename, int64(len(body)))
		if !errors.Is(err, ErrUnsupportedType) {
			t.Fatalf("%s: expected ErrUnsupportedType, got %v", filename, err)
		}
	}
}
