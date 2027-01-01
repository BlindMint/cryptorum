package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"cryptorum/internal/config"
	"github.com/go-chi/chi/v5"
	"github.com/robfig/cron/v3"
)

var taskSettingsMu sync.RWMutex
var cronTasksMu sync.Mutex
var taskEntries = map[string]cron.EntryID{}
var metadataRefreshMu sync.Mutex

type taskScheduleResponse struct {
	ID             string `json:"id"`
	Enabled        bool   `json:"enabled"`
	Cron           string `json:"cron"`
	KeepLast       int    `json:"keep_last,omitempty"`
	NextRun        int64  `json:"next_run,omitempty"`
	NextRunDisplay string `json:"next_run_display,omitempty"`
}

func taskEnabled(setting config.TaskSchedule) bool {
	if setting.Enabled != nil {
		return *setting.Enabled
	}
	return strings.TrimSpace(setting.Cron) != ""
}

func currentTaskSchedule(id string) taskScheduleResponse {
	taskSettingsMu.RLock()
	defer taskSettingsMu.RUnlock()
	task := taskScheduleResponse{ID: id}
	switch id {
	case "library_scan":
		task.Enabled = taskEnabled(appConfig.Tasks.LibraryScan)
		task.Cron = appConfig.Tasks.LibraryScan.Cron
	case "metadata_refresh":
		task.Enabled = taskEnabled(appConfig.Tasks.MetadataRefresh)
		task.Cron = appConfig.Tasks.MetadataRefresh.Cron
	case "database_backup":
		task.Enabled = appConfig.Tasks.DatabaseBackup.Enabled
		task.Cron = appConfig.Tasks.DatabaseBackup.Cron
		task.KeepLast = appConfig.Tasks.DatabaseBackup.KeepLast
	}
	if task.Enabled {
		if schedule, err := cron.ParseStandard(task.Cron); err == nil {
			next := schedule.Next(time.Now())
			if !next.IsZero() {
				task.NextRun = next.Unix()
				task.NextRunDisplay = next.Format("Jan 2, 2006 at 3:04 PM MST")
			}
		}
	}
	return task
}

func knownScheduledTask(id string) bool {
	return id == "library_scan" || id == "metadata_refresh" || id == "database_backup"
}

func getTaskSchedulesHandler(w http.ResponseWriter, r *http.Request) {
	if !requirePermission(getUserFromContext(r.Context()), PermissionViewAdmin) {
		errorResponse(w, 403, "Permission denied")
		return
	}
	jsonResponse(w, 200, map[string]any{"time_zone": time.Local.String(), "zone_offset": time.Now().Format("MST -07:00"), "tasks": []taskScheduleResponse{currentTaskSchedule("library_scan"), currentTaskSchedule("metadata_refresh"), currentTaskSchedule("database_backup")}})
}

func saveTaskSchedule(id string, task taskScheduleResponse) (taskScheduleResponse, error) {
	taskSettingsMu.Lock()
	if err := config.UpdateTaskConfig(id, task.Enabled, task.Cron, task.KeepLast); err != nil {
		taskSettingsMu.Unlock()
		return taskScheduleResponse{}, err
	}
	switch id {
	case "library_scan":
		appConfig.Tasks.LibraryScan = config.TaskSchedule{Enabled: &task.Enabled, Cron: task.Cron}
	case "metadata_refresh":
		appConfig.Tasks.MetadataRefresh = config.TaskSchedule{Enabled: &task.Enabled, Cron: task.Cron}
	case "database_backup":
		appConfig.Tasks.DatabaseBackup = config.BackupConfig{Enabled: task.Enabled, Cron: task.Cron, KeepLast: task.KeepLast}
	}
	taskSettingsMu.Unlock()
	reconfigureTaskSchedule(id)
	recordAppLog("info", "schedule", "Updated scheduled task", map[string]any{"task": id, "enabled": task.Enabled, "cron": task.Cron})
	return currentTaskSchedule(id), nil
}

func updateTaskScheduleHandler(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "task")
	if !knownScheduledTask(id) {
		errorResponse(w, 404, "Unknown scheduled task")
		return
	}
	permission := PermissionManageJobs
	if id == "database_backup" {
		permission = PermissionCreateBackups
	}
	if !requirePermission(getUserFromContext(r.Context()), permission) {
		errorResponse(w, 403, "Permission denied")
		return
	}
	var task taskScheduleResponse
	if err := json.NewDecoder(r.Body).Decode(&task); err != nil {
		errorResponse(w, 400, "Invalid request body")
		return
	}
	task.Cron = strings.TrimSpace(task.Cron)
	if task.Enabled {
		if err := validateBackupCron(task.Cron); err != nil {
			errorResponse(w, 400, fmt.Sprintf("Invalid cron schedule: %v", err))
			return
		}
		schedule, _ := cron.ParseStandard(task.Cron)
		if schedule.Next(time.Now()).IsZero() {
			errorResponse(w, 400, "Schedule has no upcoming execution")
			return
		}
	}
	if id == "database_backup" && task.KeepLast < 1 {
		errorResponse(w, 400, "Keep last must be at least 1")
		return
	}
	saved, err := saveTaskSchedule(id, task)
	if err != nil {
		slog.Error("Failed to persist scheduled task", "task", id, "error", err)
		errorResponse(w, 500, "Failed to save schedule")
		return
	}
	jsonResponse(w, 200, saved)
}

func reconfigureTaskSchedule(id string) {
	if id == "database_backup" {
		startDatabaseBackupSchedule()
		return
	}
	cronTasksMu.Lock()
	defer cronTasksMu.Unlock()
	if cronRunner == nil {
		return
	}
	if entry, ok := taskEntries[id]; ok {
		cronRunner.Remove(entry)
		delete(taskEntries, id)
	}
	task := currentTaskSchedule(id)
	if !task.Enabled || strings.TrimSpace(task.Cron) == "" {
		return
	}
	entry, err := cronRunner.AddFunc(task.Cron, func() {
		slog.Info("Running scheduled task", "task", id)
		if id == "library_scan" {
			if _, err := queueScheduledLibraryScans(); err != nil {
				slog.Error("Scheduled library scan failed", "error", err)
			}
		} else {
			if _, err := queueMetadataRefreshJob("scheduled"); err != nil {
				slog.Error("Scheduled metadata refresh failed", "error", err)
			}
		}
	})
	if err != nil {
		slog.Error("Failed to schedule task", "task", id, "error", err)
		return
	}
	taskEntries[id] = entry
}

func queueScheduledLibraryScans() ([]int64, error) {
	rows, err := appDB.Query(`SELECT id FROM library ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	jobs := []int64{}
	var failures []error
	for _, id := range ids {
		paths, err := configuredLibraryPaths(id)
		if err != nil {
			failures = append(failures, fmt.Errorf("library %d: %w", id, err))
			continue
		}
		if len(paths) == 0 {
			continue
		}
		job, _, _, err := queueLibraryScan(id, paths)
		if err != nil {
			failures = append(failures, fmt.Errorf("library %d: %w", id, err))
			continue
		}
		jobs = append(jobs, job)
	}
	return jobs, errors.Join(failures...)
}

func runScheduledTaskHandler(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "task")
	if !knownScheduledTask(id) {
		errorResponse(w, 404, "Unknown scheduled task")
		return
	}
	permission := PermissionManageJobs
	if id == "database_backup" {
		permission = PermissionCreateBackups
	}
	if id == "metadata_refresh" {
		permission = PermissionManageMetadata
	}
	if !requirePermission(getUserFromContext(r.Context()), permission) {
		errorResponse(w, 403, "Permission denied")
		return
	}
	if id == "library_scan" {
		jobs, err := queueScheduledLibraryScans()
		if err != nil && len(jobs) == 0 {
			errorResponse(w, 500, "Failed to queue library scans")
			return
		}
		response := map[string]any{"job_ids": jobs}
		if err != nil {
			response["warning"] = "Some libraries could not be queued. Check Activity and server logs."
		}
		jsonResponse(w, http.StatusAccepted, response)
		return
	}
	var job *AdminJob
	var err error
	if id == "database_backup" {
		job, err = queueDatabaseBackupJob("manual")
	} else {
		job, err = queueMetadataRefreshJob("manual")
	}
	if err != nil {
		errorResponse(w, 500, "Failed to queue task")
		return
	}
	jsonResponse(w, http.StatusAccepted, job)
}

func queueMetadataRefreshJob(trigger string) (*AdminJob, error) {
	metadataRefreshMu.Lock()
	defer metadataRefreshMu.Unlock()
	var existing int64
	err := appDB.QueryRow(`SELECT id FROM metadata_job WHERE job_type='metadata_refresh' AND status IN ('queued','running') ORDER BY id DESC LIMIT 1`).Scan(&existing)
	if err == nil {
		job, err := loadAdminJob(existing)
		return &job, err
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{"trigger": trigger})
	result, err := appDB.Exec(`INSERT INTO metadata_job(job_type,title,status,payload_json,created_at,total_items) VALUES('metadata_refresh','Refresh missing metadata','running',?,?,100)`, string(payload), time.Now().Unix())
	if err != nil {
		return nil, err
	}
	id, _ := result.LastInsertId()
	job, err := loadAdminJob(id)
	if err != nil {
		return nil, err
	}
	go func() {
		_, _ = appDB.Exec(`UPDATE metadata_job SET started_at=? WHERE id=?`, time.Now().Unix(), id)
		count, err := appScanner.RefreshMissingMetadata(100)
		if count > 0 {
			bumpFilterOptionsRevision()
		}
		status := "completed"
		var failure any
		failed := 0
		if err != nil {
			status = "failed"
			failure = err.Error()
			failed = 1
		}
		details, _ := json.Marshal(map[string]any{"updated_books": count, "trigger": trigger})
		_, _ = appDB.Exec(`UPDATE metadata_job SET status=?,total_items=?,completed_items=?,failed_items=?,error=?,result_json=?,completed_at=? WHERE id=?`, status, count+failed, count, failed, failure, string(details), time.Now().Unix(), id)
	}()
	return &job, nil
}

// A process restart cannot resume metadata extraction mid-book. Keep the failed
// attempt visible and allow a fresh scheduled/manual job to pick up missing data.
func recoverMetadataRefreshJobs() {
	if _, err := appDB.Exec(`UPDATE metadata_job SET status='failed',error='Interrupted by server restart; missing metadata can be refreshed again.',completed_at=? WHERE job_type='metadata_refresh' AND status IN ('queued','running')`, time.Now().Unix()); err != nil {
		slog.Warn("Failed to recover interrupted metadata refreshes", "error", err)
	}
}

// Recover any non-resumable background jobs that were left active when the
// server stopped or crashed so they cannot stay permanently stuck.
func recoverInterruptedBackgroundJobs() {
	now := time.Now().Unix()
	if _, err := appDB.Exec(`
		UPDATE metadata_job
		SET status = 'cancelled',
		    error = COALESCE(NULLIF(error, ''), 'Cancelled before server restart.'),
		    completed_at = ?
		WHERE job_type IN ('metadata_lookup', 'metadata_apply', 'bulk_metadata_update', 'cover_regenerate', 'database_backup')
		  AND status = 'cancelling'
	`, now); err != nil {
		slog.Warn("Failed to recover cancelling background jobs", "error", err)
	}
	if _, err := appDB.Exec(`
		UPDATE metadata_job
		SET status = 'failed',
		    error = COALESCE(NULLIF(error, ''), 'Interrupted by server restart.'),
		    completed_at = ?
		WHERE job_type IN ('metadata_lookup', 'metadata_apply', 'bulk_metadata_update', 'cover_regenerate', 'database_backup')
		  AND status IN ('queued', 'running')
	`, now); err != nil {
		slog.Warn("Failed to recover interrupted background jobs", "error", err)
	}
}
