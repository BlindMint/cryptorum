package metadata

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func encodeTestVint(v uint64) []byte {
	var out []byte
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		out = append(out, b)
		if v == 0 {
			break
		}
	}
	return out
}

func makeTestRAR5Block(blockType uint64, flags uint64, dataSize uint64, body []byte) []byte {
	var header bytes.Buffer
	header.Write(encodeTestVint(blockType))
	header.Write(encodeTestVint(flags))
	if flags&0x0002 != 0 {
		header.Write(encodeTestVint(dataSize))
	}
	header.Write(body)

	headerBytes := header.Bytes()
	sizeField := encodeTestVint(uint64(len(headerBytes)))

	var crcInput bytes.Buffer
	crcInput.Write(sizeField)
	crcInput.Write(headerBytes)
	sum := crc32.ChecksumIEEE(crcInput.Bytes())

	var out bytes.Buffer
	var crcBuf [4]byte
	binary.LittleEndian.PutUint32(crcBuf[:], sum)
	out.Write(crcBuf[:])
	out.Write(sizeField)
	out.Write(headerBytes)
	return out.Bytes()
}

func buildTestRAR5Archive(entries []struct {
	name string
	data []byte
}) []byte {
	var archive bytes.Buffer
	archive.Write([]byte{0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x01, 0x00})
	archive.Write(makeTestRAR5Block(1, 0, 0, encodeTestVint(0)))
	for _, entry := range entries {
		var body bytes.Buffer
		body.Write(encodeTestVint(0x0004))
		body.Write(encodeTestVint(uint64(len(entry.data))))
		body.Write(encodeTestVint(0))
		var dataCRC [4]byte
		binary.LittleEndian.PutUint32(dataCRC[:], crc32.ChecksumIEEE(entry.data))
		body.Write(dataCRC[:])
		body.Write(encodeTestVint(0))
		body.Write(encodeTestVint(1))
		body.Write(encodeTestVint(uint64(len(entry.name))))
		body.WriteString(entry.name)
		archive.Write(makeTestRAR5Block(2, 0x0002, uint64(len(entry.data)), body.Bytes()))
		archive.Write(entry.data)
	}
	archive.Write(makeTestRAR5Block(5, 0, 0, encodeTestVint(0)))
	return archive.Bytes()
}

func makeTestPNG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 20, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 20; x++ {
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestExtractNativeRAR5ComicMetadataAndCoverOrder(t *testing.T) {
	coverPNG := makeTestPNG(t, 200, 10, 10)
	page2PNG := makeTestPNG(t, 10, 200, 10)
	backCoverPNG := makeTestPNG(t, 10, 10, 200)

	archiveBytes := buildTestRAR5Archive([]struct {
		name string
		data []byte
	}{
		{name: "001.png", data: coverPNG},
		{name: "002.png", data: page2PNG},
		{name: "003_back_cover.png", data: backCoverPNG},
		{name: "ComicInfo.xml", data: []byte(`<ComicInfo><Title>Hellwitch Test</Title><Series>Hellwitch</Series><Publisher>Coffin Comics</Publisher></ComicInfo>`)},
	})

	dir := t.TempDir()
	cbrPath := filepath.Join(dir, "Hellwitch 01.cbr")
	if err := os.WriteFile(cbrPath, archiveBytes, 0o600); err != nil {
		t.Fatalf("write cbr: %v", err)
	}

	meta, err := extractCBXMetadata(context.Background(), cbrPath, ExtractOptions{})
	if err != nil {
		t.Fatalf("extractCBXMetadata failed: %v", err)
	}
	if meta.PageCount != 3 {
		t.Fatalf("PageCount = %d, want 3", meta.PageCount)
	}
	if meta.Title != "Hellwitch Test" {
		t.Fatalf("Title = %q, want %q", meta.Title, "Hellwitch Test")
	}
	if meta.Publisher != "Coffin Comics" {
		t.Fatalf("Publisher = %q, want %q", meta.Publisher, "Coffin Comics")
	}
	if !bytes.Equal(meta.CoverData, coverPNG) {
		t.Fatalf("CoverData did not pick page 1 (001.png); back cover or other page was selected instead")
	}
}

func TestArchiveCoverNamePriorityExcludesBackAndVariantCovers(t *testing.T) {
	cases := []struct {
		name string
		want int
	}{
		{name: "cover.jpg", want: 0},
		{name: "front_cover.jpg", want: 5},
		{name: "00_front_cover.jpg", want: 10},
		{name: "00_cover.jpg", want: 15},
		{name: "042_back_cover.jpg", want: 100},
		{name: "backcover.jpg", want: 100},
		{name: "045_variant_cover_b.jpg", want: 100},
		{name: "002_inside_cover.jpg", want: 100},
		{name: "001.jpg", want: 100},
	}

	for _, tc := range cases {
		if got := archiveCoverNamePriority(tc.name); got != tc.want {
			t.Errorf("archiveCoverNamePriority(%q) = %d, want %d", tc.name, got, tc.want)
		}
	}
}
