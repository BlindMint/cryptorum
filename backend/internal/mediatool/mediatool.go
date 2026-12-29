package mediatool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMetaTimeout    = 45 * time.Second
	DefaultConvertTimeout = 5 * time.Minute
	DefaultImageTimeout   = 30 * time.Second
	DefaultAudioTimeout   = 30 * time.Second
	DefaultPdfTimeout     = 45 * time.Second
	DefaultArchiveTimeout = 30 * time.Second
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

// AudioChapter mirrors a chapter entry emitted by `cryptorum-media audio-probe`.
type AudioChapter struct {
	Title string  `json:"title"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// AudioProbeResult mirrors the JSON payload emitted by `cryptorum-media audio-probe`.
type AudioProbeResult struct {
	Title           string         `json:"title"`
	Artists         []string       `json:"artists"`
	AlbumArtist     string         `json:"album_artist"`
	Album           string         `json:"album"`
	Publisher       string         `json:"publisher"`
	ReleaseDate     string         `json:"release_date"`
	Genre           string         `json:"genre"`
	Description     string         `json:"description"`
	Language        string         `json:"language"`
	ISBN            string         `json:"isbn"`
	ASIN            string         `json:"asin"`
	TrackNumber     int            `json:"track_number"`
	DiscNumber      int            `json:"disc_number"`
	DurationSeconds float64        `json:"duration_seconds"`
	ShowTitle       string         `json:"show_title"`
	EpisodeNumber   int            `json:"episode_number"`
	PublishedAt     string         `json:"published_at"`
	Chapters        []AudioChapter `json:"chapters"`
	HasCover        bool           `json:"has_cover"`
}

// PdfMetaResult mirrors the JSON payload emitted by `cryptorum-media pdf-meta`.
type PdfMetaResult struct {
	Title       string   `json:"title"`
	Authors     []string `json:"authors"`
	Subject     string   `json:"subject"`
	Publisher   string   `json:"publisher"`
	Description string   `json:"description"`
	PubDate     string   `json:"pub_date"`
	Language    string   `json:"language"`
	PageCount   int      `json:"page_count"`
}

// ArchiveListResult mirrors the JSON payload emitted by `cryptorum-media archive-list`.
type ArchiveListResult struct {
	Entries   []string `json:"entries"`
	PageCount int      `json:"page_count"`
}

type batchRequest struct {
	Op       string `json:"op"`
	Input    string `json:"input,omitempty"`
	Output   string `json:"output,omitempty"`
	CoverOut string `json:"cover_out,omitempty"`
	Entry    string `json:"entry,omitempty"`
	MaxW     int    `json:"max_w,omitempty"`
	MaxH     int    `json:"max_h,omitempty"`
	Quality  int    `json:"quality,omitempty"`
}

type batchResponse struct {
	OK          bool               `json:"ok"`
	Error       string             `json:"error"`
	EbookMeta   *EbookMetaResult   `json:"ebook_meta"`
	AudioProbe  *AudioProbeResult  `json:"audio_probe"`
	PdfMeta     *PdfMetaResult     `json:"pdf_meta"`
	ArchiveList *ArchiveListResult `json:"archive_list"`
	Text        string             `json:"text"`
}

type batchContextKey struct{}

// WithBatchClient attaches a persistent BatchClient to ctx so mediatool calls
// reuse a single long-lived `cryptorum-media batch` process.
func WithBatchClient(ctx context.Context, client *BatchClient) context.Context {
	if client == nil {
		return ctx
	}
	return context.WithValue(ctx, batchContextKey{}, client)
}

// BatchClientFromContext extracts an attached BatchClient if present.
func BatchClientFromContext(ctx context.Context) *BatchClient {
	if ctx == nil {
		return nil
	}
	client, _ := ctx.Value(batchContextKey{}).(*BatchClient)
	return client
}

// BatchClient manages a persistent `cryptorum-media batch` worker speaking NDJSON over stdio.
type BatchClient struct {
	mu     sync.Mutex
	bin    string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	reader *bufio.Reader
	closed bool
}

// NewBatchClient spawns a persistent `cryptorum-media batch` process and verifies it responds to ping.
func NewBatchClient() (*BatchClient, error) {
	bin, err := FindBinary()
	if err != nil {
		return nil, err
	}
	c := &BatchClient{bin: bin}
	if err := c.startLocked(); err != nil {
		return nil, err
	}
	resp, err := c.call(batchRequest{Op: "ping"})
	if err != nil || !resp.OK {
		_ = c.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("cryptorum-media batch ping failed: %s", resp.Error)
	}
	return c, nil
}

func (c *BatchClient) startLocked() error {
	cmd := exec.Command(c.bin, "batch")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return err
	}
	c.cmd = cmd
	c.stdin = stdin
	c.reader = bufio.NewReaderSize(stdout, 64*1024)
	return nil
}

func (c *BatchClient) stopLocked() {
	if c.stdin != nil {
		_ = c.stdin.Close()
		c.stdin = nil
	}
	if c.cmd != nil {
		_ = c.cmd.Wait()
		c.cmd = nil
	}
	c.reader = nil
}

// Close shuts down the persistent worker process cleanly.
func (c *BatchClient) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.stopLocked()
	return nil
}

func (c *BatchClient) call(req batchRequest) (*batchResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, fmt.Errorf("batch client is closed")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')

	for attempt := 0; attempt < 2; attempt++ {
		if c.cmd == nil {
			if err := c.startLocked(); err != nil {
				return nil, err
			}
		}
		if _, err := c.stdin.Write(payload); err != nil {
			c.stopLocked()
			continue
		}
		line, err := c.reader.ReadBytes('\n')
		if err != nil {
			c.stopLocked()
			continue
		}
		var resp batchResponse
		if err := json.Unmarshal(bytes.TrimSpace(line), &resp); err != nil {
			c.stopLocked()
			return nil, fmt.Errorf("invalid batch response JSON: %w", err)
		}
		return &resp, nil
	}
	return nil, fmt.Errorf("cryptorum-media batch worker failed after restart")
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
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "ebook-meta", Input: inputPath, CoverOut: coverOutPath})
		if err == nil {
			if !resp.OK || resp.EbookMeta == nil {
				return nil, fmt.Errorf("cryptorum-media ebook-meta failed: %s", resp.Error)
			}
			return resp.EbookMeta, nil
		}
	}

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
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "ebook-convert", Input: inputPath, Output: outputPath})
		if err == nil {
			if !resp.OK {
				return fmt.Errorf("cryptorum-media ebook-convert failed: %s", resp.Error)
			}
			return nil
		}
	}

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
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "ebook-extract-text", Input: inputPath})
		if err == nil {
			if !resp.OK {
				return "", fmt.Errorf("cryptorum-media ebook-extract-text failed: %s", resp.Error)
			}
			return resp.Text, nil
		}
	}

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

// ImageThumb generates a proportional Lanczos-resampled thumbnail (JPEG/PNG/WebP).
func ImageThumb(parentCtx context.Context, inputPath, outputPath string, maxW, maxH, quality int) error {
	if quality <= 0 {
		quality = 85
	}
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{
			Op:      "image-thumb",
			Input:   inputPath,
			Output:  outputPath,
			MaxW:    maxW,
			MaxH:    maxH,
			Quality: quality,
		})
		if err == nil {
			if !resp.OK {
				return fmt.Errorf("cryptorum-media image-thumb failed: %s", resp.Error)
			}
			return nil
		}
	}

	bin, err := FindBinary()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultImageTimeout)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		bin,
		"image-thumb",
		inputPath,
		outputPath,
		fmt.Sprintf("%d", maxW),
		fmt.Sprintf("%d", maxH),
		"--quality",
		fmt.Sprintf("%d", quality),
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("cryptorum-media image-thumb failed: %s", msg)
	}
	return nil
}

// AudioProbe extracts audio metadata, duration, chapters, and optionally embedded cover art.
func AudioProbe(parentCtx context.Context, inputPath, coverOutPath string) (*AudioProbeResult, error) {
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "audio-probe", Input: inputPath, CoverOut: coverOutPath})
		if err == nil {
			if !resp.OK || resp.AudioProbe == nil {
				return nil, fmt.Errorf("cryptorum-media audio-probe failed: %s", resp.Error)
			}
			return resp.AudioProbe, nil
		}
	}

	bin, err := FindBinary()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultAudioTimeout)
	defer cancel()

	args := []string{"audio-probe", inputPath}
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
		return nil, fmt.Errorf("cryptorum-media audio-probe failed: %s", msg)
	}

	var result AudioProbeResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		return nil, fmt.Errorf("failed to parse cryptorum-media audio-probe JSON: %w", err)
	}
	return &result, nil
}

// PdfMeta extracts PDF /Info + XMP metadata and page count using Blood's pkg/pdf.
func PdfMeta(parentCtx context.Context, inputPath string) (*PdfMetaResult, error) {
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "pdf-meta", Input: inputPath})
		if err == nil {
			if !resp.OK || resp.PdfMeta == nil {
				return nil, fmt.Errorf("cryptorum-media pdf-meta failed: %s", resp.Error)
			}
			return resp.PdfMeta, nil
		}
	}

	bin, err := FindBinary()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultPdfTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "pdf-meta", inputPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("cryptorum-media pdf-meta failed: %s", msg)
	}

	var result PdfMetaResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		return nil, fmt.Errorf("failed to parse cryptorum-media pdf-meta JSON: %w", err)
	}
	return &result, nil
}

// PdfText extracts raw plain text from a PDF file using Blood's pkg/pdf.
func PdfText(parentCtx context.Context, inputPath string) (string, error) {
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "pdf-text", Input: inputPath})
		if err == nil {
			if !resp.OK {
				return "", fmt.Errorf("cryptorum-media pdf-text failed: %s", resp.Error)
			}
			return resp.Text, nil
		}
	}

	bin, err := FindBinary()
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultConvertTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "pdf-text", inputPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("cryptorum-media pdf-text failed: %s", msg)
	}
	return stdout.String(), nil
}

// ArchiveList lists naturally sorted comic pages and ComicInfo.xml from a CBZ or CBT archive.
func ArchiveList(parentCtx context.Context, inputPath string) (*ArchiveListResult, error) {
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "archive-list", Input: inputPath})
		if err == nil {
			if !resp.OK || resp.ArchiveList == nil {
				return nil, fmt.Errorf("cryptorum-media archive-list failed: %s", resp.Error)
			}
			return resp.ArchiveList, nil
		}
	}

	bin, err := FindBinary()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultArchiveTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "archive-list", inputPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("cryptorum-media archive-list failed: %s", msg)
	}

	var result ArchiveListResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		return nil, fmt.Errorf("failed to parse cryptorum-media archive-list JSON: %w", err)
	}
	return &result, nil
}

// ArchiveExtract extracts one entry from a CBZ or CBT archive to outputPath.
func ArchiveExtract(parentCtx context.Context, inputPath, entryName, outputPath string) error {
	if batch := BatchClientFromContext(parentCtx); batch != nil {
		resp, err := batch.call(batchRequest{Op: "archive-extract", Input: inputPath, Entry: entryName, Output: outputPath})
		if err == nil {
			if !resp.OK {
				return fmt.Errorf("cryptorum-media archive-extract failed: %s", resp.Error)
			}
			return nil
		}
	}

	bin, err := FindBinary()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(parentCtx, DefaultArchiveTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "archive-extract", inputPath, entryName, outputPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("cryptorum-media archive-extract failed: %s", msg)
	}
	return nil
}
