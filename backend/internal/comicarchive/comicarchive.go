package comicarchive

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nwaples/rardecode/v2"
)

const defaultMaxDictionarySize = 512 << 20 // 512 MiB safety cap against malformed RAR headers

// Entry describes a non-directory entry inside a comic archive.
type Entry struct {
	Name         string
	UnpackedSize int64
	Solid        bool
}

var (
	rarMagic = []byte{0x52, 0x61, 0x72, 0x21, 0x1a, 0x07}
	zipMagic = []byte{0x50, 0x4b, 0x03, 0x04}
	zipEmpty = []byte{0x50, 0x4b, 0x05, 0x06}
	zipSpan  = []byte{0x50, 0x4b, 0x07, 0x08}
	szMagic  = []byte{0x37, 0x7a, 0xbc, 0xaf, 0x27, 0x1c}
)

// SniffFormat detects the real archive container format ("rar", "zip", "7z", "tar", or "")
// from file magic bytes, independent of filename extension.
func SniffFormat(filePath string) string {
	f, err := os.Open(filePath)
	if err != nil {
		return ""
	}
	defer f.Close()

	var header [265]byte
	n, _ := io.ReadFull(f, header[:])
	buf := header[:n]

	switch {
	case len(buf) >= len(rarMagic) && bytes.Equal(buf[:len(rarMagic)], rarMagic):
		return "rar"
	case len(buf) >= len(zipMagic) && (bytes.Equal(buf[:4], zipMagic) || bytes.Equal(buf[:4], zipEmpty) || bytes.Equal(buf[:4], zipSpan)):
		return "zip"
	case len(buf) >= len(szMagic) && bytes.Equal(buf[:len(szMagic)], szMagic):
		return "7z"
	case len(buf) >= 262 && bytes.Equal(buf[257:262], []byte("ustar")):
		return "tar"
	default:
		return ""
	}
}

func normalizeEntryName(name string) string {
	return strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./")
}

func entryNamesMatch(a, b string) bool {
	if a == b {
		return true
	}
	return normalizeEntryName(a) == normalizeEntryName(b)
}

// ListRAR lists all non-directory entries in a RAR archive (RAR 1.5 through RAR 5.0).
func ListRAR(filePath string) ([]Entry, error) {
	files, err := rardecode.List(filePath, rardecode.MaxDictionarySize(defaultMaxDictionarySize))
	if err != nil {
		return nil, err
	}

	entries := make([]Entry, 0, len(files))
	for _, f := range files {
		if f == nil || f.IsDir {
			continue
		}
		entries = append(entries, Entry{
			Name:         f.Name,
			UnpackedSize: f.UnPackedSize,
			Solid:        f.Solid,
		})
	}
	return entries, nil
}

// ReadRAREntry extracts a single named entry from a RAR archive (RAR 1.5 through RAR 5.0),
// using direct seek for non-solid entries and sequential decompression for solid entries.
func ReadRAREntry(filePath, entryName string, maxBytes int64) ([]byte, error) {
	files, err := rardecode.List(filePath, rardecode.MaxDictionarySize(defaultMaxDictionarySize))
	if err != nil {
		return nil, err
	}

	var matched *rardecode.File
	for _, f := range files {
		if f == nil || f.IsDir {
			continue
		}
		if entryNamesMatch(f.Name, entryName) {
			matched = f
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("entry %q not found in RAR archive", entryName)
	}

	if !matched.Solid {
		rc, openErr := matched.Open()
		if openErr == nil {
			defer rc.Close()
			return readBounded(rc, maxBytes)
		}
	}

	return readRAREntrySequential(filePath, entryName, maxBytes)
}

// ReadRAREntries extracts multiple named entries from a RAR archive.
// Non-solid entries are opened directly; if any requested entry is solid, a single
// sequential pass is used to avoid repeated solid-stream decompression.
func ReadRAREntries(filePath string, entryNames []string, maxBytes int64) (map[string][]byte, error) {
	if len(entryNames) == 0 {
		return map[string][]byte{}, nil
	}

	files, err := rardecode.List(filePath, rardecode.MaxDictionarySize(defaultMaxDictionarySize))
	if err != nil {
		return nil, err
	}

	want := make(map[string]string, len(entryNames))
	for _, name := range entryNames {
		want[normalizeEntryName(name)] = name
	}

	matched := make(map[string]*rardecode.File, len(entryNames))
	anySolid := false
	for _, f := range files {
		if f == nil || f.IsDir {
			continue
		}
		if origName, ok := want[normalizeEntryName(f.Name)]; ok {
			matched[origName] = f
			if f.Solid {
				anySolid = true
			}
		}
	}

	if len(matched) == 0 {
		return map[string][]byte{}, nil
	}

	if !anySolid {
		out := make(map[string][]byte, len(matched))
		for origName, f := range matched {
			rc, openErr := f.Open()
			if openErr != nil {
				continue
			}
			data, readErr := readBounded(rc, maxBytes)
			_ = rc.Close()
			if readErr == nil {
				out[origName] = data
			}
		}
		return out, nil
	}

	return readRAREntriesSequential(filePath, want, maxBytes)
}

func readRAREntrySequential(filePath, entryName string, maxBytes int64) ([]byte, error) {
	rc, err := rardecode.OpenReader(filePath, rardecode.MaxDictionarySize(defaultMaxDictionarySize))
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	for {
		hdr, err := rc.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("entry %q not found in RAR archive", entryName)
		}
		if err != nil {
			return nil, err
		}
		if hdr.IsDir {
			continue
		}
		if entryNamesMatch(hdr.Name, entryName) {
			return readBounded(rc, maxBytes)
		}
	}
}

func readRAREntriesSequential(filePath string, want map[string]string, maxBytes int64) (map[string][]byte, error) {
	rc, err := rardecode.OpenReader(filePath, rardecode.MaxDictionarySize(defaultMaxDictionarySize))
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	out := make(map[string][]byte, len(want))
	for len(out) < len(want) {
		hdr, err := rc.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		if hdr.IsDir {
			continue
		}
		origName, ok := want[normalizeEntryName(hdr.Name)]
		if !ok {
			continue
		}
		data, readErr := readBounded(rc, maxBytes)
		if readErr == nil {
			out[origName] = data
		}
	}
	return out, nil
}

// ListZIP lists all non-directory entries in a ZIP archive (used when a .cbr is actually a ZIP).
func ListZIP(filePath string) ([]Entry, error) {
	reader, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	entries := make([]Entry, 0, len(reader.File))
	for _, f := range reader.File {
		if f.FileInfo().IsDir() {
			continue
		}
		entries = append(entries, Entry{
			Name:         f.Name,
			UnpackedSize: int64(f.UncompressedSize64),
		})
	}
	return entries, nil
}

// ReadZIPEntry extracts a single named entry from a ZIP archive.
func ReadZIPEntry(filePath, entryName string, maxBytes int64) ([]byte, error) {
	reader, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	for _, f := range reader.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if entryNamesMatch(f.Name, entryName) {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readBounded(rc, maxBytes)
		}
	}
	return nil, fmt.Errorf("entry %q not found in ZIP archive", entryName)
}

func readBounded(r io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return io.ReadAll(r)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("archive entry exceeded size limit (%d bytes)", maxBytes)
	}
	return data, nil
}
