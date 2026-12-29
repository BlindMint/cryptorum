package covers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"

	"cryptorum/internal/coverprefs"
	"cryptorum/internal/mediatool"
)

const (
	coverFrameWidth  = 1200
	coverFrameHeight = 1800
)

// Settings controls cover regeneration and thumbnail shaping.
type Settings struct {
	PreserveFullCover    bool    `json:"preserve_full_cover"`
	VerticalCropping     bool    `json:"vertical_cropping"`
	HorizontalCropping   bool    `json:"horizontal_cropping"`
	AspectRatioThreshold float64 `json:"aspect_ratio_threshold"`
	SmartCropping        bool    `json:"smart_cropping"`
	ComicSpreadFallback  string  `json:"comic_spread_fallback"`
}

// DefaultSettings returns the fallback cover settings used when none are saved.
func DefaultSettings() Settings {
	return Settings{
		PreserveFullCover:    true,
		VerticalCropping:     true,
		HorizontalCropping:   true,
		AspectRatioThreshold: 2.5,
		SmartCropping:        true,
		ComicSpreadFallback:  coverprefs.ComicSpreadFallbackRight,
	}
}

// LoadSettings reads the persisted cover settings from app_settings.
func LoadSettings(db *sql.DB) Settings {
	settings := DefaultSettings()

	var raw string
	if err := db.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, "book_covers").Scan(&raw); err != nil {
		return settings
	}

	if raw == "" {
		return settings
	}

	_ = json.Unmarshal([]byte(raw), &settings)
	if !strings.Contains(raw, "preserve_full_cover") {
		settings.PreserveFullCover = true
	}
	if settings.AspectRatioThreshold <= 0 {
		settings.AspectRatioThreshold = DefaultSettings().AspectRatioThreshold
	}
	settings.ComicSpreadFallback = coverprefs.NormalizeComicSpreadFallback(settings.ComicSpreadFallback, false)

	return settings
}

// SaveSettings persists the cover settings to app_settings.
func SaveSettings(db *sql.DB, settings Settings) error {
	if settings.AspectRatioThreshold <= 0 {
		settings.AspectRatioThreshold = DefaultSettings().AspectRatioThreshold
	}
	settings.ComicSpreadFallback = coverprefs.NormalizeComicSpreadFallback(settings.ComicSpreadFallback, false)

	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}

	_, err = db.Exec(`INSERT OR REPLACE INTO app_settings (key, value) VALUES (?, ?)`, "book_covers", string(data))
	return err
}

const (
	maxCoverPixels    = 100_000_000
	maxCoverDimension = 20_000
)

// DetectExtension returns a filename extension for the supplied image bytes.
func DetectExtension(data []byte) string {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")) {
		return ".png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return ".jpg"
	}
	if len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))) {
		return ".gif"
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return ".webp"
	}
	return ".jpg"
}

// ProcessCover optionally crops and re-encodes supported cover images.
func ProcessCover(data []byte, settings Settings) ([]byte, error) {
	return ProcessCoverWithContext(context.Background(), data, settings)
}

// ProcessCoverWithContext processes a cover image using Blood's cryptorum-media
// (Lanczos3 resampling + native 2:3 framing / smart crop) when available,
// falling back transparently to the pure-Go implementation otherwise.
func ProcessCoverWithContext(ctx context.Context, data []byte, settings Settings) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}

	format := strings.ToLower(strings.TrimPrefix(DetectExtension(data), "."))
	if format == "webp" && !settings.PreserveFullCover {
		return data, nil
	}

	if processed, ok := processCoverWithMediaTool(ctx, data, format, settings); ok {
		return processed, nil
	}

	if format == "webp" {
		return data, nil
	}

	cfg, decoded, err := decodeImage(data)
	if err != nil {
		return data, nil
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return data, nil
	}

	if settings.PreserveFullCover {
		canvas := fitCoverToCanvas(decoded, coverFrameWidth, coverFrameHeight)
		return encodeCover(canvas, format)
	}

	targetW, targetH := cfg.Width, cfg.Height
	startX, startY := 0, 0
	cropped := false

	if settings.VerticalCropping && float64(cfg.Height)/float64(cfg.Width) > settings.AspectRatioThreshold {
		targetH = int(float64(cfg.Width) * settings.AspectRatioThreshold)
		if targetH > 0 && targetH < cfg.Height {
			if settings.SmartCropping {
				startY = findCropStartY(decoded, targetH)
			}
			if startY+targetH > cfg.Height {
				startY = cfg.Height - targetH
			}
			cropped = true
		}
	} else if settings.HorizontalCropping && float64(cfg.Width)/float64(cfg.Height) > settings.AspectRatioThreshold {
		targetW = int(float64(cfg.Height) * settings.AspectRatioThreshold)
		if targetW > 0 && targetW < cfg.Width {
			if settings.SmartCropping {
				startX = findCropStartX(decoded, targetW)
			}
			if startX+targetW > cfg.Width {
				startX = cfg.Width - targetW
			}
			cropped = true
		}
	}

	if !cropped {
		return data, nil
	}

	rect := image.Rect(startX, startY, startX+targetW, startY+targetH)
	croppedImg := cropImage(decoded, rect)
	return encodeCover(croppedImg, format)
}

func processCoverWithMediaTool(ctx context.Context, data []byte, format string, settings Settings) ([]byte, bool) {
	if _, err := mediatool.FindBinary(); err != nil {
		return nil, false
	}
	ext := ".jpg"
	switch format {
	case "png", "gif":
		ext = ".png"
	case "webp":
		ext = ".webp"
	}

	tmpDir, err := os.MkdirTemp("", "cryptorum-cover-proc-*")
	if err != nil {
		return nil, false
	}
	defer os.RemoveAll(tmpDir)

	inPath := filepath.Join(tmpDir, "in"+DetectExtension(data))
	outPath := filepath.Join(tmpDir, "out"+ext)
	if err := os.WriteFile(inPath, data, 0o600); err != nil {
		return nil, false
	}

	opts := mediatool.CoverProcessOptions{
		PreserveFullCover:    settings.PreserveFullCover,
		VerticalCropping:     settings.VerticalCropping,
		HorizontalCropping:   settings.HorizontalCropping,
		AspectRatioThreshold: settings.AspectRatioThreshold,
		SmartCropping:        settings.SmartCropping,
		MaxW:                 coverFrameWidth,
		MaxH:                 coverFrameHeight,
		Quality:              92,
	}

	if err := mediatool.DefaultImagePool().Do(ctx, func(poolCtx context.Context) error {
		return mediatool.CoverProcess(poolCtx, inPath, outPath, opts)
	}); err != nil {
		return nil, false
	}

	out, err := os.ReadFile(outPath)
	if err != nil || len(out) == 0 {
		return nil, false
	}
	return out, true
}

func fitCoverToCanvas(src image.Image, maxW, maxH int) *image.NRGBA {
	if maxW <= 0 {
		maxW = coverFrameWidth
	}
	if maxH <= 0 {
		maxH = coverFrameHeight
	}

	srcW, srcH := src.Bounds().Dx(), src.Bounds().Dy()
	fitW, fitH := fitSizeNoUpscale(srcW, srcH, maxW, maxH)
	canvasW, canvasH := fitCanvasToTargetAspect(fitW, fitH, maxW, maxH)

	canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
	bg := sampleAverageColor(src)
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)

	scaled := scaleBilinear(src, fitW, fitH)
	offsetX := (canvasW - fitW) / 2
	offsetY := (canvasH - fitH) / 2
	draw.Draw(canvas, image.Rect(offsetX, offsetY, offsetX+fitW, offsetY+fitH), scaled, image.Point{}, draw.Over)
	return canvas
}

// fitCanvasToTargetAspect sizes a 2:3 (maxW:maxH) canvas tightly around fitW x fitH
// so smaller covers fill at least one full edge without upscaling or four-sided padding.
func fitCanvasToTargetAspect(fitW, fitH, maxW, maxH int) (int, int) {
	if fitW <= 0 || fitH <= 0 || maxW <= 0 || maxH <= 0 {
		return maxW, maxH
	}
	if fitW*maxH >= fitH*maxW {
		canvasW := fitW
		canvasH := int(math.Round(float64(fitW) * float64(maxH) / float64(maxW)))
		if canvasH < fitH {
			canvasH = fitH
		}
		if canvasH > maxH {
			canvasH = maxH
		}
		return canvasW, canvasH
	}
	canvasH := fitH
	canvasW := int(math.Round(float64(fitH) * float64(maxW) / float64(maxH)))
	if canvasW < fitW {
		canvasW = fitW
	}
	if canvasW > maxW {
		canvasW = maxW
	}
	return canvasW, canvasH
}

func fitSizeNoUpscale(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW <= 0 || srcH <= 0 || maxW <= 0 || maxH <= 0 {
		return maxW, maxH
	}
	if srcW <= maxW && srcH <= maxH {
		return srcW, srcH
	}
	return fitSize(srcW, srcH, maxW, maxH)
}

func fitSize(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW <= 0 || srcH <= 0 || maxW <= 0 || maxH <= 0 {
		return maxW, maxH
	}
	scale := math.Min(float64(maxW)/float64(srcW), float64(maxH)/float64(srcH))
	if scale <= 0 {
		return maxW, maxH
	}
	w := int(math.Round(float64(srcW) * scale))
	h := int(math.Round(float64(srcH) * scale))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if w > maxW {
		w = maxW
	}
	if h > maxH {
		h = maxH
	}
	return w, h
}

func scaleBilinear(src image.Image, dstW, dstH int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW <= 0 || dstH <= 0 {
		return dst
	}

	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	if srcW <= 0 || srcH <= 0 {
		return dst
	}
	if srcW == dstW && srcH == dstH {
		draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Src)
		return dst
	}

	// Convert source once to NRGBA for fast pixel access.
	srcRGBA := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	draw.Draw(srcRGBA, srcRGBA.Bounds(), src, sb.Min, draw.Src)

	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)

	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(math.Floor(sy))
		y1 := y0 + 1
		if y0 >= srcH {
			y0 = srcH - 1
		}
		if y1 >= srcH {
			y1 = srcH - 1
		}
		wy := sy - float64(y0)
		if wy < 0 {
			wy = 0
		}

		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(math.Floor(sx))
			x1 := x0 + 1
			if x0 >= srcW {
				x0 = srcW - 1
			}
			if x1 >= srcW {
				x1 = srcW - 1
			}
			wx := sx - float64(x0)
			if wx < 0 {
				wx = 0
			}

			i00 := srcRGBA.PixOffset(x0, y0)
			i10 := srcRGBA.PixOffset(x1, y0)
			i01 := srcRGBA.PixOffset(x0, y1)
			i11 := srcRGBA.PixOffset(x1, y1)
			di := dst.PixOffset(x, y)

			w00 := (1 - wx) * (1 - wy)
			w10 := wx * (1 - wy)
			w01 := (1 - wx) * wy
			w11 := wx * wy

			for c := 0; c < 4; c++ {
				v := float64(srcRGBA.Pix[i00+c])*w00 +
					float64(srcRGBA.Pix[i10+c])*w10 +
					float64(srcRGBA.Pix[i01+c])*w01 +
					float64(srcRGBA.Pix[i11+c])*w11
				if v < 0 {
					v = 0
				} else if v > 255 {
					v = 255
				}
				dst.Pix[di+c] = uint8(math.Round(v))
			}
		}
	}
	return dst
}

func sampleAverageColor(img image.Image) color.NRGBA {
	bounds := img.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return color.NRGBA{R: 24, G: 24, B: 24, A: 255}
	}

	samplesX := 8
	samplesY := 8
	var sumR, sumG, sumB uint64
	var count uint64
	denomX := samplesX - 1
	denomY := samplesY - 1
	if denomX < 1 {
		denomX = 1
	}
	if denomY < 1 {
		denomY = 1
	}

	for y := 0; y < samplesY; y++ {
		py := bounds.Min.Y + int(float64(y)*float64(bounds.Dy()-1)/float64(denomY))
		for x := 0; x < samplesX; x++ {
			px := bounds.Min.X + int(float64(x)*float64(bounds.Dx()-1)/float64(denomX))
			r, g, b, _ := img.At(px, py).RGBA()
			sumR += uint64(r >> 8)
			sumG += uint64(g >> 8)
			sumB += uint64(b >> 8)
			count++
		}
	}

	if count == 0 {
		return color.NRGBA{R: 24, G: 24, B: 24, A: 255}
	}

	avg := color.NRGBA{
		R: uint8(sumR / count),
		G: uint8(sumG / count),
		B: uint8(sumB / count),
		A: 255,
	}

	return blendToward(avg, color.NRGBA{R: 18, G: 18, B: 18, A: 255}, 0.18)
}

func blendToward(base, target color.NRGBA, weight float64) color.NRGBA {
	if weight < 0 {
		weight = 0
	}
	if weight > 1 {
		weight = 1
	}
	inverse := 1 - weight
	return color.NRGBA{
		R: uint8(float64(base.R)*inverse + float64(target.R)*weight),
		G: uint8(float64(base.G)*inverse + float64(target.G)*weight),
		B: uint8(float64(base.B)*inverse + float64(target.B)*weight),
		A: 255,
	}
}

func encodeCover(img image.Image, format string) ([]byte, error) {
	var out bytes.Buffer
	switch format {
	case "png", "gif":
		if err := png.Encode(&out, img); err != nil {
			return nil, err
		}
	default:
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 92}); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

// SaveCoverBytes writes cover bytes to a canonical cover path for the book.
func SaveCoverBytes(coversPath string, bookID int64, data []byte) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	if !isSupportedCoverBytes(data) {
		return "", fmt.Errorf("unsupported cover image data")
	}

	if err := os.MkdirAll(coversPath, 0o755); err != nil {
		return "", fmt.Errorf("failed to create covers directory: %w", err)
	}

	ext := DetectExtension(data)
	coverPath := filepath.Join(coversPath, fmt.Sprintf("%d%s", bookID, ext))

	tmp, err := os.CreateTemp(coversPath, fmt.Sprintf(".cover-%d-*%s", bookID, ext))
	if err != nil {
		return "", fmt.Errorf("failed to create temp cover file: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to write cover: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to set cover permissions: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to close temp cover file: %w", err)
	}
	if err := os.Rename(tmpPath, coverPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to save cover: %w", err)
	}

	return coverPath, nil
}

func isSupportedCoverBytes(data []byte) bool {
	if len(data) == 0 {
		return false
	}

	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		return validCoverDimensions(cfg.Width, cfg.Height)
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return true
	}
	return false
}

func validCoverDimensions(width, height int) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	if width > maxCoverDimension || height > maxCoverDimension {
		return false
	}
	return int64(width)*int64(height) <= maxCoverPixels
}

func decodeImage(data []byte) (image.Config, image.Image, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return image.Config{}, nil, err
	}
	if format == "" {
		return image.Config{}, nil, fmt.Errorf("unknown image format")
	}
	if !validCoverDimensions(cfg.Width, cfg.Height) {
		return image.Config{}, nil, fmt.Errorf("cover image dimensions %dx%d exceed safe limits", cfg.Width, cfg.Height)
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return image.Config{}, nil, err
	}
	return cfg, img, nil
}

func cropImage(src image.Image, rect image.Rectangle) *image.NRGBA {
	rect = rect.Intersect(src.Bounds())
	dst := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(dst, dst.Bounds(), src, rect.Min, draw.Src)
	return dst
}

func findCropStartY(img image.Image, targetHeight int) int {
	bounds := img.Bounds()
	limit := bounds.Dy() - targetHeight
	if limit <= 0 {
		return 0
	}

	for y := 0; y <= limit; y++ {
		if rowHasContent(img, y) {
			return y
		}
	}
	return 0
}

func findCropStartX(img image.Image, targetWidth int) int {
	bounds := img.Bounds()
	limit := bounds.Dx() - targetWidth
	if limit <= 0 {
		return 0
	}

	for x := 0; x <= limit; x++ {
		if columnHasContent(img, x) {
			return x
		}
	}
	return 0
}

func rowHasContent(img image.Image, y int) bool {
	bounds := img.Bounds()
	if y < 0 || y >= bounds.Dy() {
		return false
	}

	samples := samplePositions(bounds.Dx())
	baseR, baseG, baseB, _ := img.At(bounds.Min.X, bounds.Min.Y+y).RGBA()
	for _, x := range samples {
		r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
		if colorDelta(baseR, baseG, baseB, r, g, b) > 9000 {
			return true
		}
	}
	return false
}

func columnHasContent(img image.Image, x int) bool {
	bounds := img.Bounds()
	if x < 0 || x >= bounds.Dx() {
		return false
	}

	samples := samplePositions(bounds.Dy())
	baseR, baseG, baseB, _ := img.At(bounds.Min.X+x, bounds.Min.Y).RGBA()
	for _, y := range samples {
		r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
		if colorDelta(baseR, baseG, baseB, r, g, b) > 9000 {
			return true
		}
	}
	return false
}

func samplePositions(length int) []int {
	if length <= 1 {
		return []int{0}
	}
	const samples = 8
	step := length / samples
	if step < 1 {
		step = 1
	}

	positions := make([]int, 0, samples+1)
	for pos := 0; pos < length; pos += step {
		positions = append(positions, pos)
	}
	if positions[len(positions)-1] != length-1 {
		positions = append(positions, length-1)
	}
	return positions
}

func colorDelta(r1, g1, b1, r2, g2, b2 uint32) uint32 {
	dr := absDiff(r1, r2)
	dg := absDiff(g1, g2)
	db := absDiff(b1, b2)
	return dr + dg + db
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}
