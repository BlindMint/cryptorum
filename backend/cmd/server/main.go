package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/robfig/cron/v3"

	"cryptorum/internal/audiometa"
	"cryptorum/internal/auth"
	"cryptorum/internal/config"
	"cryptorum/internal/db"
	"cryptorum/internal/mediatool"
	"cryptorum/internal/scanner"
	"cryptorum/internal/watcher"
)

var (
	appConfig           *config.Config
	appDB               *db.DB
	appScanner          *scanner.Scanner
	appWatcher          *watcher.Watcher
	cronRunner          *cron.Cron
	backupCronRunner    *cron.Cron
	backupCronMu        sync.Mutex
	scanningLibraries   map[int64]bool
	scanningLibrariesMu sync.RWMutex
	libraryScanLimiter  chan struct{}
	libraryScanWorker   atomic.Bool
	isScanning          bool
	maintenanceMode     atomic.Bool
)

func main() {
	// Initialize logger
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// Load configuration
	configPath := "config.yaml"
	if len(os.Args) > 1 {
		configPath = os.Args[1]
	}

	var err error
	appConfig, err = config.Load(configPath)
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}

	// Initialize scanning libraries map
	scanningLibraries = make(map[int64]bool)
	libraryScanLimiter = make(chan struct{}, 1)

	// Initialize database
	appDB, err = db.New(appConfig.Server.DataPath)
	if err != nil {
		slog.Error("Failed to initialize database", "error", err)
		os.Exit(1)
	}
	defer appDB.Close()

	bootstrapUser, err := ensureBootstrapUser()
	if err != nil {
		slog.Error("Failed to ensure bootstrap user", "error", err)
		os.Exit(1)
	}
	_ = bootstrapUser

	if err := ensureBootstrapOwnership(); err != nil {
		slog.Error("Failed to initialize ownership", "error", err)
		os.Exit(1)
	}

	sessionStore = auth.NewStore(appDB.DB, appConfig.Auth.SessionDuration)
	sessionStore.CleanupExpired()

	startupTime := time.Now().Unix()
	if count, err := closeStaleReadingSessions(startupTime); err != nil {
		slog.Error("Failed to reconcile stale reading sessions", "error", err)
		os.Exit(1)
	} else if count > 0 {
		slog.Info("Closed stale reading sessions after restart", "count", count)
	}

	// Initialize scanner
	appScanner = scanner.NewWithWorkers(appDB.DB, appConfig.Server.DataPath, appConfig.GetCoversPath(), appConfig.Scan.PreparationWorkers)
	if count, err := appScanner.RepairSwappedFilenameMetadata(); err != nil {
		slog.Error("Failed to repair swapped filename metadata", "error", err)
	} else if count > 0 {
		slog.Info("Repaired swapped filename metadata", "count", count)
	}
	recoverMetadataRefreshJobs()
	recoverInterruptedBackgroundJobs()
	requeueInterruptedLibraryScans()
	signalLibraryScanWorker()

	// Initialize router
	r := chi.NewRouter()

	// Middleware
	r.Use(middleware.RequestID)
	r.Use(trustedProxyRealIPMiddleware)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(requestTimeoutMiddleware(60 * time.Second))
	r.Use(slowAPILogMiddleware)

	// Initialize routes
	initRoutes(r)

	// Seed configured libraries synchronously before starting the watcher so
	// fresh boots watch all configured roots, then scan asynchronously.
	seedConfiguredLibraries()
	go performInitialScan()

	// Initialize file watcher
	initializeWatcher()

	// Start background cron tasks
	startCronTasks()

	// Create server
	port := appConfig.Server.Port
	if port == "" {
		port = "6060"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           r,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	// Start server
	go func() {
		slog.Info("Server starting", "port", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("Server failed to start", "error", err)
			os.Exit(1)
		}
	}()

	// Wait for shutdown signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	<-quit
	slog.Info("Server shutting down")
	scanWorkerMu.Lock()
	scanShutdown.Store(true)
	scanWorkerMu.Unlock()
	shutdownDeadline := time.Now().Add(8 * time.Second)

	// Stop watcher
	if appWatcher != nil {
		appWatcher.Stop()
	}

	// Stop cron and wait briefly for any running scheduled job to finish.
	if cronRunner != nil {
		cronCtx := cronRunner.Stop()
		select {
		case <-cronCtx.Done():
		case <-time.After(3 * time.Second):
			slog.Warn("Timed out waiting for cron tasks during shutdown")
		}
	}
	stopDatabaseBackupSchedule()

	if !waitForScanShutdown(time.Until(shutdownDeadline)) {
		slog.Warn("Scan shutdown deadline reached; unfinished work will recover after restart")
	}

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		slog.Error("Server shutdown failed", "error", err)
		mediatool.CloseDefaultPools()
		os.Exit(1)
	}
	mediatool.CloseDefaultPools()

	slog.Info("Server stopped gracefully")
}

func isLongRunningRoute(path string) bool {
	if path == "/api/events" {
		return true
	}
	for _, suffix := range []string{"/file", "/processed-file", "/download", "/convert", "/continuous", "/text", "/stream"} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return strings.Contains(path, "/continuous/") || strings.Contains(path, "/epub/")
}

func requestTimeoutMiddleware(timeout time.Duration) func(http.Handler) http.Handler {
	timeoutMW := middleware.Timeout(timeout)
	return func(next http.Handler) http.Handler {
		wrapped := timeoutMW(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isLongRunningRoute(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			wrapped.ServeHTTP(w, r)
		})
	}
}

func isTrustedProxyRemoteAddr(remoteAddr string) bool {
	host := remoteAddr
	if parsedHost, _, err := net.SplitHostPort(remoteAddr); err == nil && parsedHost != "" {
		host = parsedHost
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

// trustedProxyRealIPMiddleware only trusts forwarded client IP headers when the
// direct TCP peer is a local or private-network reverse proxy, preventing
// external clients from spoofing X-Forwarded-For to bypass brute-force limits.
func trustedProxyRealIPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isTrustedProxyRemoteAddr(r.RemoteAddr) {
			if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
				parts := strings.Split(xff, ",")
				if candidate := strings.TrimSpace(parts[0]); net.ParseIP(candidate) != nil {
					r.RemoteAddr = candidate
				}
			} else if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(xri) != nil {
				r.RemoteAddr = xri
			}
		}
		next.ServeHTTP(w, r)
	})
}

func mediaScopeMatchesPath(mediaScope, filePath string) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filePath)), ".")
	isAudio := audiometa.Supported(ext)
	switch normalizeLibraryMediaScope(mediaScope) {
	case "audio":
		return isAudio
	case "books":
		return !isAudio
	default:
		return true
	}
}

func seedConfiguredLibraries() {
	for _, lib := range appConfig.Libraries {
		audioDefaultCategory := lib.AudioDefaultCategory
		if !validAudioCategory(audioDefaultCategory) {
			audioDefaultCategory = "audiobook"
		}
		mediaScope := normalizeLibraryMediaScope(lib.MediaScope)
		var libraryID int64
		err := appDB.QueryRow("SELECT id FROM library WHERE name = ? AND owner_user_id = ?", lib.Name, 1).Scan(&libraryID)
		if err != nil {
			libraryID, err = getFirstAvailableLibraryID(appDB)
			if err != nil {
				slog.Error("Failed to find available library ID", "name", lib.Name, "error", err)
				continue
			}
			_, err = appDB.Exec("INSERT INTO library (id, name, owner_user_id, audio_default_category, media_scope) VALUES (?, ?, ?, ?, ?)", libraryID, lib.Name, 1, audioDefaultCategory, mediaScope)
			if err != nil {
				slog.Error("Failed to create library", "name", lib.Name, "error", err)
				continue
			}
			for _, path := range lib.Paths {
				_, _ = appDB.Exec("INSERT INTO library_path (library_id, path) VALUES (?, ?)", libraryID, path)
			}
		}
		if strings.TrimSpace(lib.MediaScope) != "" {
			if _, err := appDB.Exec("UPDATE library SET media_scope = ? WHERE id = ?", mediaScope, libraryID); err != nil {
				slog.Error("Failed to update configured library media scope", "name", lib.Name, "error", err)
			}
		}
	}
}

func performInitialScan() {
	slog.Info("Starting initial library scan")

	for _, lib := range appConfig.Libraries {
		var libraryID int64
		if err := appDB.QueryRow("SELECT id FROM library WHERE name = ? AND owner_user_id = ?", lib.Name, 1).Scan(&libraryID); err != nil {
			continue
		}

		paths, err := configuredLibraryPaths(libraryID)
		if err == nil {
			_, _, _, err = queueLibraryScan(libraryID, paths)
		}
		if err != nil {
			slog.Error("Failed to queue initial library scan", "name", lib.Name, "error", err)
		}
	}
}

func initializeWatcher() {
	var err error
	appWatcher, err = watcher.New(
		appDB.DB,
		appConfig.Server.DataPath,
		appConfig.Bookdrop.Path,
		func(path string) {
			slog.Info("File changed, rescanning", "path", path)
			rows, err := appDB.Query(`
				SELECT lp.library_id, lp.path, COALESCE(l.media_scope, 'mixed')
				FROM library_path lp
				JOIN library l ON l.id = lp.library_id
				ORDER BY length(lp.path) DESC, lp.library_id ASC
			`)
			if err != nil {
				return
			}
			var libraryID int64
			for rows.Next() {
				var id int64
				var root, scope string
				if rows.Scan(&id, &root, &scope) != nil {
					continue
				}
				rel, err := filepath.Rel(root, path)
				if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && mediaScopeMatchesPath(scope, path) {
					libraryID = id
					break
				}
			}
			rows.Close()
			if libraryID > 0 {
				if _, err := queueFileImport(libraryID, path, 0); err != nil {
					slog.Warn("Failed to queue changed file", "error", err)
				}
			}
		},
	)
	if err != nil {
		slog.Error("Failed to initialize file watcher", "error", err)
		return
	}

	// Library paths edited in the app are authoritative for watching too.
	var allPaths []string
	rows, err := appDB.Query(`SELECT DISTINCT path FROM library_path ORDER BY path`)
	if err != nil {
		slog.Error("Failed to load watched library paths", "error", err)
		return
	}
	for rows.Next() {
		var path string
		if rows.Scan(&path) == nil {
			allPaths = append(allPaths, path)
		}
	}
	rows.Close()

	if err := appWatcher.Start(allPaths); err != nil {
		slog.Error("Failed to start file watcher", "error", err)
	}
}

func startCronTasks() {
	cronTasksMu.Lock()
	cronRunner = cron.New()
	cronRunner.Start()
	cronTasksMu.Unlock()
	reconfigureTaskSchedule("library_scan")
	reconfigureTaskSchedule("metadata_refresh")
	startDatabaseBackupSchedule()
}

// Helper function for JSON responses
func jsonResponse(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
	}
	w.WriteHeader(status)
	if data != nil {
		json.NewEncoder(w).Encode(data)
	}
}

func slowAPILogMiddleware(next http.Handler) http.Handler {
	const threshold = 500 * time.Millisecond

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		duration := time.Since(start)
		if duration < threshold {
			return
		}

		slog.Warn(
			"Slow API request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", ww.Status(),
			"duration_ms", duration.Milliseconds(),
			"request_id", middleware.GetReqID(r.Context()),
		)
	})
}

// Helper function for error responses
func errorResponse(w http.ResponseWriter, status int, message string) {
	jsonResponse(w, status, map[string]string{"error": message})
}
