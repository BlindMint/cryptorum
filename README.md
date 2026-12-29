# Cryptorum

A personal digital library application for self-hosting. Organize, read, and manage your ebook, comic, and audiobook collection from a single, streamlined interface.

## Features

- **Multiple Format Support**: EPUB/text ebooks, PDF, CBZ/CBR/CB7/CBT comics, and MP3/M4B/M4A/other audiobooks
- **Library Organization**: Organize books and audio by folder-backed libraries and custom collections, with per-library discovery exclusions
- **Built-in Readers**: Read books directly in the app with dedicated readers for ebooks, PDFs, comics, audiobooks, and speed reading
- **Local Audio Library**: Organize scanned audiobooks, music, and podcast files with playlists, queues, chapters, bookmarks, listening progress, and per-book or per-show playback speed
- **EmbedPDF PDF Reader**: PDF reading is powered by EmbedPDF/PDFium, not PDF.js, with app-integrated progress, resume, search access, auto-hiding chrome, and theme-aware controls
- **Full-Text Search**: Find books quickly with SQLite FTS5 search
- **OPDS 2 Catalog**: Browse and download the library from compatible reading apps
- **Reading Progress**: Track and resume progress across supported readers, with cover progress bars for opened books
- **Discovery**: Dashboard discovery and similar-book recommendations can exclude selected libraries while keeping those books searchable and readable
- **Cover Metadata**: Optional file-format chips on covers, including library, dashboard, collection, and similar-item cards
- **Speed Reader**: RSVP word-at-a-time reading mode for text formats
- **Single-User Design**: Simple authentication with password protection

## Screenshots

A quick tour of the main library, reader, and settings views:

<p align="center">
  <img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/01-dashboard.png" alt="Cryptorum dashboard" width="900">
</p>

| Dashboard | Book Details | Reader |
|-----------|--------------|--------|
| <a href="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/01-dashboard.png"><img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/01-dashboard.png" alt="Dashboard" width="260"></a> | <a href="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/02-book-details.png"><img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/02-book-details.png" alt="Book details" width="260"></a> | <a href="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/03-reader.png"><img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/03-reader.png" alt="Reader" width="260"></a> |

| Settings | Reader Settings | Reading History | Statistics |
|----------|-----------------|-----------------|------------|
| <a href="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/04-settings-01.png"><img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/04-settings-01.png" alt="Settings" width="200"></a> | <a href="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/05-settings-02.png"><img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/05-settings-02.png" alt="Reader settings" width="200"></a> | <a href="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/06-reading-history.png"><img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/06-reading-history.png" alt="Reading history" width="200"></a> | <a href="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/07-statistics.png"><img src="https://raw.githubusercontent.com/BlindMint/cryptorum/refs/heads/master/docs/images/07-statistics.png" alt="Statistics" width="200"></a> |

## Quick Start

### Prerequisites

- Docker and Docker Compose (builds the frontend, Go backend, and [Blood](https://blood-lang.org/) media/WASM tooling automatically)
- Books stored as files on your server

### Building Blood Tooling Locally

Docker compiles and bundles both [Blood](https://blood-lang.org/) projects automatically during image build. For local development outside Docker, install Blood (`v0.0.26` or newer) and Clang 16+, then build:

```bash
# Native media CLI & persistent scan batch worker (tools/cryptorum-media)
cd tools/cryptorum-media
blood check && blood test && blood build -o cryptorum-media

# Optional WebAssembly module for client-side speed-reader acceleration (tools/cryptorum-wasm)
cd ../cryptorum-wasm
blood check && blood test && blood build --target wasm32-unknown-unknown --emit cdylib -o ../../frontend/static/wasm/cryptorum_wasm.wasm
```

Point the backend at a custom binary location with `CRYPTORUM_MEDIA_BIN` (or place `cryptorum-media` on your `PATH`). If `cryptorum_wasm.wasm` is not built locally, the frontend automatically falls back to its pure TypeScript implementation. See [tools/README.md](tools/README.md) for subcommands, formats, and architecture details.

### Configuration

Create a `config.yaml` file:

```yaml
server:
  port: 6060
  data_path: /data

scan:
  preparation_workers: 2  # 1–4; archive extraction and database writes stay serial

auth:
  mode: password            # Required: "password" or "none"
  username: username
  password_hash: "$2a$10$..."  # bcrypt hash of your password
  session_duration: 720h

libraries:
  - name: Books
    paths:
      - /books/fiction
      - /books/nonfiction
  - name: Comics
    paths:
      - /books/comics
  - name: Music
    media_scope: audio
    audio_default_category: music
    paths:
      - /audio/music

bookdrop:
  path: /bookdrop         # Drop files here for auto-import

metadata:
  providers:
    - google_books
    - open_library
  auto_fetch_on_import: true
```

### Generating a Password Hash

Generate a bcrypt hash for your password:

```bash
cd backend
read -rsp "Password: " CRYPTORUM_PASSWORD
printf '\n'
printf '%s' "$CRYPTORUM_PASSWORD" | go run ./cmd/hash-password
unset CRYPTORUM_PASSWORD
```

### Docker Deployment

```bash
# Build and start
docker compose up -d

# View logs
docker compose logs -f
```

The app will be available at `http://localhost:6060` (or your configured port).

The Docker image builds and bundles two [Blood](https://blood-lang.org/) artifacts:

- **`cryptorum-media`** (native CLI + persistent NDJSON `batch` worker): handles non-EPUB ebook normalization/conversion and metadata/cover extraction (`mobi`, `azw3`, `fb2`, `rtf`, `txt`, `html`, `docx`, `odt`), cover normalization/smart-cropping and WebP cover thumbnail generation, audio container probing (`mp3`, `m4a`, `m4b`, `flac`, `ogg`, `opus`, `wav`), PDF metadata/page-count/text extraction and fast-path page-1 JPEG cover extraction, and native `.cbz`/`.cbt`/`.cb7` comic archive listing/extraction. Already-valid EPUBs take a direct fast path without re-encoding.
- **`cryptorum_wasm.wasm`** (freestanding WebAssembly module): accelerates client-side speed-reader tokenization, batch fuzzy filter search, and natural sorting in the browser, with transparent TypeScript fallbacks.

The runtime container stays slim (`debian:trixie-slim`), retaining only `p7zip-full` (for `.cbr` and encrypted/exotic `.cb7` fallback) and `poppler-utils` (for rendered PDF cover fallback).

## Readers

Cryptorum includes separate reader experiences for each major format family:

- **EPUB/text ebooks** use epub.js plus the app's processed EPUB cache for continuous or paginated reading.
- **PDFs** use EmbedPDF's Svelte viewer, backed by PDFium WebAssembly. The current PDF reader does not use PDF.js.
- **Comics** use the app's CBX reader for archive formats such as CBZ, CBR, CB7, and CBT.
- **Audio** uses a persistent player that continues across the app and inside readers. The dedicated Audio area keeps local audiobooks, music, podcasts, and playlists organized separately from the book catalog while sharing the same library folders and scanner.
- **Speed Reader** provides an RSVP-style mode for text-readable formats.

Reader controls are designed to stay out of the way while reading. PDF, EPUB, and comic
readers include auto-hiding top controls, center-tap show/hide behavior, draggable/tappable
progress sliders, manual fullscreen controls, and progress saving/resume support. PDF and
speed reader settings also include a "keep screen on" option for long mobile reading sessions.

## Volume Mounts

| Path | Description |
|------|-------------|
| `/data` | SQLite database, covers, cache |
| `/books` | Your book library files |
| `/bookdrop` | Auto-import folder |

## Folders

Open **Folders** beside All Books in the sidebar to browse source directories.
The default roots are `/books`, the configured absolute Bookdrop path, and library
paths. Library roots use the final directory name, with underscores displayed as
spaces. Nested default roots are combined into their parent tree. To expose other
mounted content directories or use friendly labels, configure an explicit list:

```yaml
folders:
  roots:
    - name: Books
      path: /books
    - name: Comics
      path: /comics
    - name: Bookdrop
      path: /bookdrop
```

Paths are absolute **container paths**, so add the corresponding mounts to Docker
Compose first. An explicit list replaces the default roots. System directories,
application data, and symlinks escaping a root are excluded. The directory picker
also uses these approved roots. Changing this configuration requires a restart.

The filename-first list and optional cover grid show live folders, including empty
folders and unindexed files. Filter the current folder, enable **Include subfolders**
for recursive results, or use **Find anywhere** to search indexed filenames, paths,
and metadata titles across all roots. Breadcrumbs and URLs preserve the location.
Large live walks stop at 50,000 entries and report that the results are incomplete;
choose a narrower folder to browse or select everything reliably.

Opening an indexed file selects that exact format. Metadata actions use the existing
individual and bulk editors. Selecting multiple formats of one book edits its
metadata once; the selection displays separate file and book counts. **Select all
indexed files in this scope** includes matching files beyond the loaded page.

Select supported unindexed files and choose a covering library to index them, or
scan the current folder and its subfolders. If no library covers the folder, use
**Add this folder as a library**. These actions use the existing background jobs;
partial indexing does not mark files elsewhere in the library as missing. Source
files are not renamed or moved by the browser, and read-only content mounts work.


## Bulk metadata editing

Bulk metadata fields start blank and are immediately editable. Blank fields leave
existing values unchanged; erasing a draft cancels that field's change. Use **Clear**
to explicitly erase existing metadata, or **Reset** to discard a field's draft.

Entered authors replace existing authors unless **Add to existing authors** is
checked. Publisher, language, and series replace existing values, with **Only fill
missing** available beside each field. Series numbers stay unchanged unless edited
or **Number sequentially** is enabled; sequential numbering supports custom starting
numbers, increments, and book ordering.

**Add tags** and **Remove tags** can be used together. Removal happens before addition,
so a tag listed in both is kept. **Clear existing tags before adding** replaces all
tags with the entered additions, or clears them if no additions are entered.
Status and rating remain unchanged until selected. Review the pending changes and
optional before/after preview, then use **Save** to continue editing or **Save & Close**.
Updates retain the existing background-job reporting and metadata revision history.


## Authentication

Cryptorum is explicitly single-user. Authentication protects that one library owner account; it does not provide additional accounts, roles, or per-user libraries.

Set `auth.mode` explicitly:

- `password` requires `username` and `password_hash` and uses revocable, server-side sessions.
- `none` disables the login screen. Use it only when access is already restricted by your network or another trusted authentication layer.

Cryptorum does not ship default credentials. Generate a password hash during setup and keep `config.yaml` out of source control.

Changing the configured username or password hash revokes existing sessions. When upgrading a database that previously contained additional accounts, Cryptorum preserves those rows and their data for safety, revokes their sessions, and prevents new accounts from being created. The single owner account can access every library.

## OPDS 2

Cryptorum can expose the library as an OPDS 2 catalog. Open **Settings → OPDS** to enable or disable the catalog, choose its title, and copy the catalog URL. The default URL is:

```text
https://your-cryptorum-host/opds/
```

The catalog includes all books with available files, recently added books, libraries, authors, series, collections, and search. Each available file format is offered as a separate acquisition link.

When `auth.mode` is `password`, OPDS clients use the same configured username and password through HTTP Basic authentication. When `auth.mode` is `none`, the catalog is available without authentication. Use HTTPS whenever the catalog is accessed outside a trusted local network; Basic authentication does not encrypt credentials on its own.

## Development

```bash
# Blood media CLI (required for non-EPUB ebooks, WebP thumbnails, audio probing, PDF/CBZ helpers)
cd tools/cryptorum-media
blood build -o cryptorum-media

# Blood WebAssembly module (optional; frontend falls back to TypeScript)
cd ../cryptorum-wasm
blood build --target wasm32-unknown-unknown --emit cdylib -o ../../frontend/static/wasm/cryptorum_wasm.wasm

# Backend
cd ../../backend
CRYPTORUM_MEDIA_BIN=../tools/cryptorum-media/cryptorum-media go run ./cmd/server ../config.yaml

# Frontend
cd ../frontend
npm ci
npm run dev
```

## Tech Stack

- **Backend**: Go + chi router + SQLite
- **Frontend**: SvelteKit + Tailwind CSS
- **Readers**: epub.js, EmbedPDF/PDFium, custom CBX/audio/speed readers
- **Media & WASM Tooling**: Custom `cryptorum-media` native CLI/batch worker and `cryptorum-wasm` WebAssembly module written in [Blood](https://blood-lang.org/) (see [tools/README.md](tools/README.md))

## License

This project is licensed under the MIT License. See [LICENSE](./LICENSE).

## Scheduled Tasks

Open **Settings → System → Scheduled Tasks** to configure library scans, missing
metadata refreshes, and database backups. Each task supports an on/off switch,
daily and weekly schedules, hourly intervals, custom five-field cron, and Run now.
The panel shows the server time zone and the next saved run. Backup retention is
configured alongside the backup schedule; manual backup, download, and restore
actions remain in the Backups section below. General → Libraries also links to
the automatic scan settings.

Saving persists the selected task to `config.yaml` and replaces its timer
immediately, without a server restart. Existing schedules remain enabled unless
explicitly disabled. Disabling a schedule leaves queued/running work intact; use
**Settings → Activity** to pause or cancel scans. File-watcher imports and initial
scans at server startup are independent of the recurring scan schedule. Metadata
refreshes process up to 100 books with missing metadata per run and appear in
Activity.
