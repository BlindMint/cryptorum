package covers

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestCoversRejectsSVGAndDimensionBombs(t *testing.T) {
	svgPayload := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect width="10" height="10"/></svg>`)
	if isSupportedCoverBytes(svgPayload) {
		t.Fatalf("expected SVG cover bytes to be rejected")
	}
	if _, err := SaveCoverBytes(t.TempDir(), 1, svgPayload); err == nil {
		t.Fatalf("expected SaveCoverBytes to reject SVG payload")
	}

	// Craft a minimal valid PNG header claiming 50000x50000 pixels (decompression bomb).
	var bomb bytes.Buffer
	bomb.Write([]byte("\x89PNG\r\n\x1a\n"))
	_ = binary.Write(&bomb, binary.BigEndian, uint32(13))
	bomb.WriteString("IHDR")
	_ = binary.Write(&bomb, binary.BigEndian, uint32(50000))
	_ = binary.Write(&bomb, binary.BigEndian, uint32(50000))
	bomb.Write([]byte{8, 2, 0, 0, 0})
	_ = binary.Write(&bomb, binary.BigEndian, uint32(0)) // CRC ignored by DecodeConfig
	if isSupportedCoverBytes(bomb.Bytes()) {
		t.Fatalf("expected oversized PNG cover bomb to be rejected")
	}

	// Valid small PNG must still be accepted.
	img := image.NewRGBA(image.Rect(0, 0, 10, 15))
	img.Set(0, 0, color.RGBA{R: 20, G: 40, B: 60, A: 255})
	var valid bytes.Buffer
	if err := png.Encode(&valid, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if !isSupportedCoverBytes(valid.Bytes()) {
		t.Fatalf("expected valid PNG to be accepted")
	}
	if got := DetectExtension(valid.Bytes()); got != ".png" {
		t.Fatalf("DetectExtension = %q, want .png", got)
	}
}
