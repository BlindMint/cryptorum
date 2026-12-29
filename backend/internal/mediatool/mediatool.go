package mediatool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultMetaTimeout    = 45 * time.Second
	DefaultConvertTimeout = 5 * time.Minute
)

// EbookMetaResult mirrors the JSON payload emitted by `cryptorum-media ebook-meta`.
type EbookMetaResult struct {
	Title       string   `json:"title"`
	Authors     []string `json:"authors"`
	Publisher   string   `json:"publisher"`
	PubDate     string   `json:"pub_date"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	ISBN        string   `json:"isbn"`
	ASIN        string   `json:"asin"`
	Language    string   `json:"language"`
	Series      string   `json:"series"`
	SeriesIndex string   `json:"series_index"`
	HasCover    bool     `json:"has_cover"`
}

// FindBinary locates the `cryptorum-media` executable built from Blood.
// Precedence:
//  1. CRYPTORUM_MEDIA_BIN environment variable
//  2. PATH lookup for "cryptorum-media"
//  3. Sibling binary next to the current executable
//  4. Workspace-relative tools/cryptorum-media/cryptorum-media
func FindBinary() (string, error) {
	if override := strings.TrimSpace(os.Getenv("CRYPTORUM_MEDIA_BIN")); override != "" {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override, nil
		}
		return "", fmt.Errorf("CRYPTORUM_MEDIA_BIN=%q is not an accessible file", override)
	}

	if path, err := exec.LookPath("cryptorum-media"); err == nil {
		return path, nil
	}

	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "cryptorum-media"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "cryptorum-media"),
			filepath.Join(wd, "tools", "cryptorum-media", "cryptorum-media"),
			filepath.Join(wd, "..", "tools", "cryptorum-media", "cryptorum-media"),
			filepath.Join(wd, "..", "..", "tools", "cryptorum-media", "cryptorum-media"),
		)
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("cryptorum-media binary not found; build tools/cryptorum-media or set CRYPTORUM_MEDIA_BIN")
}

// EbookMeta extracts structured metadata and optionally writes the embedded cover image.
func EbookMeta(parentCtx context.Context, inputPath, coverOutPath string) (*EbookMetaResult, error) {
	bin, err := FindBinary()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultMetaTimeout)
	defer cancel()

	args := []string{"ebook-meta", inputPath}
	if strings.TrimSpace(coverOutPath) != "" {
		args = append(args, "--cover-out", coverOutPath)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("cryptorum-media ebook-meta failed: %s", msg)
	}

	var result EbookMetaResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		return nil, fmt.Errorf("failed to parse cryptorum-media ebook-meta JSON: %w", err)
	}
	return &result, nil
}

// EbookConvert converts an ebook file into the target format implied by outputPath's extension.
func EbookConvert(parentCtx context.Context, inputPath, outputPath string) error {
	bin, err := FindBinary()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultConvertTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "ebook-convert", inputPath, outputPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("cryptorum-media ebook-convert failed: %s", msg)
	}
	return nil
}

// EbookExtractText extracts normalized plain text from an ebook or PDF file.
func EbookExtractText(parentCtx context.Context, inputPath string) (string, error) {
	bin, err := FindBinary()
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultConvertTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "ebook-extract-text", inputPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("cryptorum-media ebook-extract-text failed: %s", msg)
	}
	return stdout.String(), nil
}
