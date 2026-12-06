package service

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestValidatePendingWineLabelImageRequiresMatchingSupportedImage(t *testing.T) {
	var encoded bytes.Buffer
	source := image.NewRGBA(image.Rect(0, 0, 2, 2))
	source.Set(0, 0, color.White)
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}

	mimeType, extension, err := validatePendingWineLabelImage(encoded.Bytes(), "image/png")
	if err != nil {
		t.Fatalf("valid PNG was rejected: %v", err)
	}
	if mimeType != "image/png" || extension != ".png" {
		t.Fatalf("validated image = (%q, %q), want image/png and .png", mimeType, extension)
	}
	if _, _, err := validatePendingWineLabelImage(encoded.Bytes(), "image/jpeg"); !errors.Is(err, ErrInvalidPendingWineLabelImage) {
		t.Fatalf("MIME mismatch error = %v, want ErrInvalidPendingWineLabelImage", err)
	}
	if _, _, err := validatePendingWineLabelImage([]byte("not an image"), "image/png"); !errors.Is(err, ErrInvalidPendingWineLabelImage) {
		t.Fatalf("invalid image error = %v, want ErrInvalidPendingWineLabelImage", err)
	}
}

func TestLegacyLabelImageServesOnlySafeRegularFiles(t *testing.T) {
	originalDir := IMAGE_OUTPUT_DIR
	IMAGE_OUTPUT_DIR = t.TempDir()
	t.Cleanup(func() { IMAGE_OUTPUT_DIR = originalDir })

	imagePath := filepath.Join(IMAGE_OUTPUT_DIR, "thumb_label.png")
	if err := os.WriteFile(imagePath, []byte("png"), 0600); err != nil {
		t.Fatal(err)
	}
	path, mimeType, err := legacyLabelImage("thumb_label.png")
	if err != nil {
		t.Fatalf("valid legacy label was rejected: %v", err)
	}
	if path != imagePath || mimeType != "image/png" {
		t.Fatalf("legacy label = (%q, %q), want (%q, image/png)", path, mimeType, imagePath)
	}

	if _, _, err := legacyLabelImage("../thumb_label.png"); !errors.Is(err, ErrPendingWineLabelImageUnavailable) {
		t.Fatalf("path traversal error = %v, want ErrPendingWineLabelImageUnavailable", err)
	}
	if _, _, err := legacyLabelImage("thumb_missing.jpg"); !errors.Is(err, ErrPendingWineLabelImageUnavailable) {
		t.Fatalf("missing file error = %v, want ErrPendingWineLabelImageUnavailable", err)
	}
}
