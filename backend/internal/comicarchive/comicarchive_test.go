package comicarchive

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

func encodeVint(v uint64) []byte {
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

func rar5Block(blockType uint64, flags uint64, extra []byte, dataSize uint64, body []byte) []byte {
	var header bytes.Buffer
	header.Write(encodeVint(blockType))
	header.Write(encodeVint(flags))
	if flags&0x0001 != 0 {
		header.Write(encodeVint(uint64(len(extra))))
	}
	if flags&0x0002 != 0 {
		header.Write(encodeVint(dataSize))
	}
	header.Write(body)
	if len(extra) > 0 {
		header.Write(extra)
	}

	headerBytes := header.Bytes()
	sizeField := encodeVint(uint64(len(headerBytes)))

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

// buildTestRAR5 builds a minimal, spec-compliant RAR 5.0 archive with stored entries.
func buildTestRAR5(files map[string][]byte) []byte {
	var archive bytes.Buffer
	// RAR 5.0 signature: "Rar!\x1a\x07\x01\x00"
	archive.Write([]byte{0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x01, 0x00})

	// Main archive header (type=1, flags=0, archiveFlags=0)
	archive.Write(rar5Block(1, 0, nil, 0, encodeVint(0)))

	for name, data := range files {
		var body bytes.Buffer
		// File flags: 0x0004 (CRC32 present)
		body.Write(encodeVint(0x0004))
		// Unpacked size
		body.Write(encodeVint(uint64(len(data))))
		// Attributes
		body.Write(encodeVint(0))
		// Data CRC32 (4 bytes LE)
		var dataCRC [4]byte
		binary.LittleEndian.PutUint32(dataCRC[:], crc32.ChecksumIEEE(data))
		body.Write(dataCRC[:])
		// Compression information: version=0, solid=0, method=0 (store), dict=0 => 0
		body.Write(encodeVint(0))
		// Host OS: 1 (Unix)
		body.Write(encodeVint(1))
		// Name length + name
		body.Write(encodeVint(uint64(len(name))))
		body.WriteString(name)

		// Header flags: 0x0002 (data area present)
		archive.Write(rar5Block(2, 0x0002, nil, uint64(len(data)), body.Bytes()))
		archive.Write(data)
	}

	// End of archive header (type=5, flags=0, endFlags=0)
	archive.Write(rar5Block(5, 0, nil, 0, encodeVint(0)))
	return archive.Bytes()
}

func TestRAR5SniffListAndRead(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "hellwitch.cbr")

	entries := map[string][]byte{
		"Hellwitch/[001] Cover.jpg": []byte("fake-jpeg-cover-bytes"),
		"Hellwitch/002.jpg":         []byte("fake-jpeg-page-2-bytes"),
		"ComicInfo.xml":             []byte("<ComicInfo><Title>Hellwitch</Title></ComicInfo>"),
	}
	if err := os.WriteFile(archivePath, buildTestRAR5(entries), 0o600); err != nil {
		t.Fatalf("write rar5 fixture: %v", err)
	}

	if got := SniffFormat(archivePath); got != "rar" {
		t.Fatalf("SniffFormat = %q, want %q", got, "rar")
	}

	listed, err := ListRAR(archivePath)
	if err != nil {
		t.Fatalf("ListRAR failed: %v", err)
	}
	if len(listed) != len(entries) {
		t.Fatalf("ListRAR returned %d entries, want %d", len(listed), len(entries))
	}

	// Verify reading entry with brackets and spaces in name works cleanly.
	gotCover, err := ReadRAREntry(archivePath, "Hellwitch/[001] Cover.jpg", 1024)
	if err != nil {
		t.Fatalf("ReadRAREntry failed: %v", err)
	}
	if !bytes.Equal(gotCover, entries["Hellwitch/[001] Cover.jpg"]) {
		t.Fatalf("ReadRAREntry content mismatch: got %q", string(gotCover))
	}

	// Verify backslash separator normalization matches too.
	gotPage2, err := ReadRAREntry(archivePath, `Hellwitch\002.jpg`, 1024)
	if err != nil {
		t.Fatalf("ReadRAREntry with backslashes failed: %v", err)
	}
	if !bytes.Equal(gotPage2, entries["Hellwitch/002.jpg"]) {
		t.Fatalf("ReadRAREntry backslash content mismatch: got %q", string(gotPage2))
	}

	// Verify batch read returns multiple entries.
	batch, err := ReadRAREntries(archivePath, []string{"ComicInfo.xml", "Hellwitch/[001] Cover.jpg"}, 1024)
	if err != nil {
		t.Fatalf("ReadRAREntries failed: %v", err)
	}
	if !bytes.Equal(batch["ComicInfo.xml"], entries["ComicInfo.xml"]) ||
		!bytes.Equal(batch["Hellwitch/[001] Cover.jpg"], entries["Hellwitch/[001] Cover.jpg"]) {
		t.Fatalf("ReadRAREntries returned unexpected map: %+v", batch)
	}

	// Verify maxBytes cap is enforced.
	if _, err := ReadRAREntry(archivePath, "Hellwitch/002.jpg", 5); err == nil {
		t.Fatalf("expected error when entry exceeds maxBytes")
	}
}

func TestZIPMasqueradingAsCBR(t *testing.T) {
	tmpDir := t.TempDir()
	archivePath := filepath.Join(tmpDir, "disguised.cbr")

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("001.jpg")
	if err != nil {
		t.Fatalf("zip create entry: %v", err)
	}
	_, _ = w.Write([]byte("zip-cover-bytes"))
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	_ = f.Close()

	if got := SniffFormat(archivePath); got != "zip" {
		t.Fatalf("SniffFormat = %q, want %q", got, "zip")
	}

	listed, err := ListZIP(archivePath)
	if err != nil || len(listed) != 1 || listed[0].Name != "001.jpg" {
		t.Fatalf("ListZIP = %+v, err=%v", listed, err)
	}

	data, err := ReadZIPEntry(archivePath, "001.jpg", 1024)
	if err != nil || string(data) != "zip-cover-bytes" {
		t.Fatalf("ReadZIPEntry = %q, err=%v", string(data), err)
	}
}
