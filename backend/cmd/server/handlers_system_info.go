package main

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"cryptorum/internal/mediatool"
)

var serverStartedAt = time.Now()

type systemInfoResponse struct {
	GoVersion          string `json:"go_version"`
	OSArch             string `json:"os_arch"`
	UptimeSeconds      int64  `json:"uptime_seconds"`
	DBSizeBytes        int64  `json:"db_size_bytes"`
	CoversSizeBytes    int64  `json:"covers_size_bytes"`
	CacheSizeBytes     int64  `json:"cache_size_bytes"`
	BackupsSizeBytes   int64  `json:"backups_size_bytes"`
	BackupCount        int    `json:"backup_count"`
	LibraryCount       int64  `json:"library_count"`
	CollectionCount    int64  `json:"collection_count"`
	BookCount          int64  `json:"book_count"`
	AudioCount         int64  `json:"audio_count"`
	FileCount          int64  `json:"file_count"`
	MediaToolAvailable bool   `json:"media_tool_available"`
	MediaToolPath      string `json:"media_tool_path,omitempty"`
}

func fileSizeIfExists(path string) int64 {
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}

func dirSizeAndCount(root string) (int64, int) {
	if root == "" {
		return 0, 0
	}
	var total int64
	var count int
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
			count++
		}
		return nil
	})
	return total, count
}

func getSystemInfoHandler(w http.ResponseWriter, r *http.Request) {
	current := getUserFromContext(r.Context())
	if !requirePermission(current, PermissionViewAdmin) && !requirePermission(current, PermissionManageLibraries) {
		errorResponse(w, http.StatusForbidden, "Permission denied")
		return
	}

	resp := systemInfoResponse{
		GoVersion:     runtime.Version(),
		OSArch:        runtime.GOOS + "/" + runtime.GOARCH,
		UptimeSeconds: int64(time.Since(serverStartedAt).Seconds()),
	}

	if appConfig != nil {
		dbPath := appConfig.GetDBPath()
		resp.DBSizeBytes = fileSizeIfExists(dbPath) + fileSizeIfExists(dbPath+"-wal")
		resp.CoversSizeBytes, _ = dirSizeAndCount(appConfig.GetCoversPath())
		resp.CacheSizeBytes, _ = dirSizeAndCount(appConfig.GetBookCachePath())
		resp.BackupsSizeBytes, resp.BackupCount = dirSizeAndCount(appConfig.GetBackupsPath())
	}

	if appDB != nil {
		_ = appDB.QueryRow(`SELECT COUNT(*) FROM library`).Scan(&resp.LibraryCount)
		_ = appDB.QueryRow(`SELECT COUNT(*) FROM shelf`).Scan(&resp.CollectionCount)
		_ = appDB.QueryRow(`SELECT COUNT(*) FROM book WHERE EXISTS (SELECT 1 FROM book_file bf WHERE bf.book_id = book.id AND bf.missing_at IS NULL)`).Scan(&resp.BookCount)
		_ = appDB.QueryRow(`SELECT COUNT(*) FROM audio_item WHERE missing_at IS NULL`).Scan(&resp.AudioCount)
		_ = appDB.QueryRow(`SELECT COUNT(*) FROM book_file WHERE missing_at IS NULL`).Scan(&resp.FileCount)
	}

	if binPath, err := mediatool.FindBinary(); err == nil && binPath != "" {
		resp.MediaToolAvailable = true
		resp.MediaToolPath = binPath
	}

	jsonResponse(w, http.StatusOK, resp)
}
