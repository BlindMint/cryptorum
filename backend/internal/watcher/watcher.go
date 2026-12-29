package watcher

import (
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watcher watches directories for file changes
type Watcher struct {
	db             *sql.DB
	watcher        *fsnotify.Watcher
	dataPath       string
	bookdropPath   string
	debounceTimers map[string]*time.Timer
	mu             sync.Mutex
	onFileAdded    func(path string)
}

// New creates a new file watcher
func New(db *sql.DB, dataPath string, bookdropPath string, onFileAdded func(path string)) (*Watcher, error) {
	fsWatcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	w := &Watcher{
		db:             db,
		watcher:        fsWatcher,
		dataPath:       dataPath,
		bookdropPath:   bookdropPath,
		debounceTimers: make(map[string]*time.Timer),
		onFileAdded:    onFileAdded,
	}

	return w, nil
}

// Start starts watching directories
func (w *Watcher) Start(libraryPaths []string) error {
	// Watch library paths without auto-creating missing mountpoints/directories.
	for _, path := range libraryPaths {
		if err := w.addWatch(path, false); err != nil {
			slog.Warn("Skipping unavailable library watch path", "path", path, "error", err)
		}
	}

	// Watch bookdrop path (create local bookdrop directory if configured and missing).
	if w.bookdropPath != "" {
		if err := w.addWatch(w.bookdropPath, true); err != nil {
			slog.Error("Failed to watch bookdrop path", "path", w.bookdropPath, "error", err)
		}
	}

	// Start event processing goroutine
	go w.processEvents()

	return nil
}

// addWatch adds a directory to the watcher.
// When createIfMissing is false, missing directories are not created so unmounted
// drives or network volumes are never shadowed by empty local directories.
func (w *Watcher) addWatch(path string, createIfMissing bool) error {
	if createIfMissing {
		if err := os.MkdirAll(path, 0755); err != nil {
			return err
		}
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return os.ErrInvalid
		}
	}

	// Add the directory to the watcher
	if err := w.watcher.Add(path); err != nil {
		return err
	}

	// Walk and add all subdirectories
	err := filepath.Walk(path, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			// Skip hidden directories
			if strings.HasPrefix(info.Name(), ".") && p != path {
				return filepath.SkipDir
			}
			if err := w.watcher.Add(p); err != nil {
				slog.Debug("Failed to watch subdirectory", "path", p, "error", err)
			}
		}
		return nil
	})

	return err
}

// Stop stops the watcher and cancels pending debounce timers.
func (w *Watcher) Stop() {
	w.mu.Lock()
	for key, timer := range w.debounceTimers {
		timer.Stop()
		delete(w.debounceTimers, key)
	}
	w.mu.Unlock()
	w.watcher.Close()
}

// processEvents processes file system events
func (w *Watcher) processEvents() {
	for {
		select {
		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			w.handleEvent(event)
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			slog.Error("Watcher error", "error", err)
		}
	}
}

// handleEvent handles a file system event
func (w *Watcher) handleEvent(event fsnotify.Event) {
	// Only process create and write events
	if event.Op&(fsnotify.Create|fsnotify.Write) == 0 {
		return
	}

	// Skip directories (but watch newly created/moved directory subtrees and enqueue pre-existing files)
	info, err := os.Stat(event.Name)
	if err != nil {
		return
	}
	if info.IsDir() {
		if event.Op&fsnotify.Create != 0 {
			base := filepath.Base(event.Name)
			if strings.HasPrefix(base, ".") {
				return
			}
			if err := w.addWatch(event.Name, false); err != nil {
				slog.Debug("Failed to watch new directory", "path", event.Name, "error", err)
			}
			_ = filepath.Walk(event.Name, func(p string, fi os.FileInfo, walkErr error) error {
				if walkErr != nil || fi == nil {
					return nil
				}
				if fi.IsDir() {
					if p != event.Name && strings.HasPrefix(fi.Name(), ".") {
						return filepath.SkipDir
					}
					return nil
				}
				if isProcessableFile(p) {
					w.scheduleFile(p, true)
				}
				return nil
			})
		}
		return
	}

	// Skip non-processable files
	if !isProcessableFile(event.Name) {
		return
	}

	w.scheduleFile(event.Name, event.Op&fsnotify.Create != 0)
}

func (w *Watcher) scheduleFile(path string, isNew bool) {
	w.mu.Lock()
	if existing, exists := w.debounceTimers[path]; exists {
		existing.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(3*time.Second, func() {
		w.mu.Lock()
		if w.debounceTimers[path] == timer {
			delete(w.debounceTimers, path)
		}
		w.mu.Unlock()

		w.processFile(path, isNew)
	})
	w.debounceTimers[path] = timer
	w.mu.Unlock()
}

func isPathWithinDir(path, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	if cleanPath == cleanDir {
		return true
	}
	return strings.HasPrefix(cleanPath, cleanDir+string(filepath.Separator))
}

// processFile processes a file after debounce
func (w *Watcher) processFile(path string, isNew bool) {
	// Check if it's in the bookdrop directory using a path-separator boundary
	if isPathWithinDir(path, w.bookdropPath) {
		w.handleBookdropFile(path)
		return
	}

	// It's a library file change
	if w.onFileAdded != nil {
		w.onFileAdded(path)
	}
}

// handleBookdropFile handles a new file in the bookdrop directory
func (w *Watcher) handleBookdropFile(path string) {
	filename := filepath.Base(path)

	// Check if already pending in bookdrop queue (allow re-dropping previously imported/rejected filenames)
	var existingID int64
	err := w.db.QueryRow(`
		SELECT id FROM bookdrop_file WHERE path = ? AND status = 'pending'
	`, path).Scan(&existingID)

	if err == nil {
		// Already in queue, skip
		slog.Debug("Bookdrop file already in queue", "path", path)
		return
	}

	// Add to bookdrop queue
	_, err = w.db.Exec(`
		INSERT INTO bookdrop_file (filename, path, status, added_at)
		VALUES (?, ?, 'pending', ?)
	`, filename, path, time.Now().Unix())

	if err != nil {
		slog.Error("Failed to add bookdrop file", "path", path, "error", err)
		return
	}

	slog.Info("New file in bookdrop", "path", path)
}

// isProcessableFile checks if a file is a supported format
func isProcessableFile(filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" {
		return false
	}
	ext = ext[1:] // Remove the dot

	supportedFormats := map[string]bool{
		"epub": true, "pdf": true,
		"cbz": true, "cbr": true, "cb7": true,
		"mp3": true, "m4a": true, "m4b": true,
		"flac": true, "ogg": true, "wav": true,
		"mobi": true, "azw3": true,
		"fb2": true, "rtf": true, "txt": true,
	}

	return supportedFormats[ext]
}
