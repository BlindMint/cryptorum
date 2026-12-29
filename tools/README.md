# Cryptorum Blood Tooling

Cryptorum uses two self-contained [Blood](https://blood-lang.org/) projects in `tools/` for native media processing and client-side WebAssembly acceleration while keeping Docker images small and fast.

## `tools/cryptorum-media`

A native Blood CLI binary (built into `/usr/local/bin/cryptorum-media` in Docker) invoked by the Go backend via `backend/internal/mediatool`.

### Capabilities & Subcommands

| Subcommand | Purpose |
|---|---|
| `ebook-meta <input> [--cover-out <path>]` | Extract JSON metadata and embedded cover images from `epub`, `mobi`, `azw3`, `fb2`, `rtf`, `docx`, `odt`, `html`, and `txt`. |
| `ebook-convert <input> <output>` | Normalize non-EPUB ebooks into canonical EPUB (or `fb2`, `rtf`, `txt`). Valid EPUB-to-EPUB requests pass through losslessly. |
| `ebook-extract-text <input>` | Extract plain UTF-8 text for full-text search indexing and speed reading. |
| `image-thumb <input> <output> <max_w> <max_h> [--quality N]` | Resize covers with Lanczos resampling and encode WebP/JPEG/PNG thumbnails. |
| `cover-process <input> <output> [flags]` | Normalize covers (aspect-ratio bounds, smart-crop, Lanczos3 resize, JPEG encoding). |
| `audio-probe <input> [--cover-out <path>]` | Probe duration, bitrate, codec, tags, chapters, and embedded cover art from `mp3`, `m4a`, `m4b`, `flac`, `ogg`, `opus`, and `wav`. |
| `pdf-meta <input>` | Extract PDF metadata and page counts. |
| `pdf-text <input>` | Extract plain text from PDF documents. |
| `pdf-cover <input> <output>` | Fast-path extraction of embedded page-1 JPEG XObject covers from image-based/scanned PDFs. |
| `archive-list <input>` | List entries in `.cbz` (ZIP), `.cbt` (TAR), and `.cb7` (7-Zip: Copy/LZMA1/LZMA2/Deflate) comic archives. |
| `archive-extract <input> <entry> <output>` | Extract a single page/entry from `.cbz`, `.cbt`, or `.cb7` archives. |
| `batch` | Persistent NDJSON stdio worker used by library scans and pooled cover/comic requests to amortize process startup. |

### Building & Testing

Requires [Blood](https://blood-lang.org/) (`v0.0.26`+) and Clang 16+:

```bash
cd tools/cryptorum-media
blood pkg fetch
blood check --all-errors
blood lint
blood test
blood build -o cryptorum-media
```

On hosts without Clang/LLD installed, pure unit tests can be run on the VM engine (`blood test --engine vm`), and full native tests run automatically inside the `blood-build` stage of the root `Dockerfile`:

```bash
docker build --target blood-build .
```

Set `CRYPTORUM_MEDIA_BIN=/path/to/cryptorum-media` when running the Go backend locally if the binary is not on `PATH`.

## `tools/cryptorum-wasm`

A freestanding Blood WebAssembly module (`wasm32-unknown-unknown --emit cdylib`) bundled into `/app/static/wasm/cryptorum_wasm.wasm` in Docker and loaded on demand by `frontend/src/lib/utils/blood-wasm.ts`.

### Exported Functions

- `wasm_version()` — ABI version check.
- `speed_tokenize(input, out)` — Tokenizes book text into cleaned speed-reader words, paragraph boundaries, and an FNV-1a fingerprint.
- `cover_smart_crop(...)` — Computes edge-energy crop offsets for tall/wide covers.
- `natural_sort_cmp(a, b)` — Natural numeric-aware string comparison.
- `natural_sort_indices(candidates, out)` — Batch natural alphanumeric sorting over `0x1F`-delimited lists (used in `FilterPanel.svelte`).
- `fuzzy_filter_batch(query, candidates, out)` — Batch lenient/fuzzy search matching (stop words, singularization, prefix/substring, Damerau-Levenshtein) over `0x1F`-delimited lists (used in `FilterPanel.svelte`).

If the `.wasm` artifact is unavailable (for example, during local `npm run dev` without building the WASM target), the frontend transparently falls back to its equivalent TypeScript implementation.

### Building & Testing

```bash
cd tools/cryptorum-wasm
blood check --all-errors
blood lint
blood test
blood build --target wasm32-unknown-unknown --emit cdylib -o ../../frontend/static/wasm/cryptorum_wasm.wasm
```
