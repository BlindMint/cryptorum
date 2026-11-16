package main

import (
	"cryptorum/internal/scanner"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cryptorum/internal/config"
	"github.com/robfig/cron/v3"
	"github.com/spf13/viper"
)

func setupTaskScheduleTest(t *testing.T) string {
	t.Helper()
	setupDashboardHandlerTestDB(t)
	previousConfig, previousRunner, previousEntries := appConfig, cronRunner, taskEntries
	previousBackup := backupCronRunner
	previousScanner := appScanner
	appScanner = nil
	viper.Reset()
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "server:\n  port: 7777\ntasks:\n  library_scan:\n    cron: '0 */6 * * *'\n  metadata_refresh:\n    cron: '0 3 * * 0'\n  database_backup:\n    enabled: true\n    cron: '0 4 * * 1'\n    keep_last: 14\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	viper.SetConfigFile(path)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	appConfig = &config.Config{}
	if err := viper.Unmarshal(appConfig); err != nil {
		t.Fatal(err)
	}
	cronRunner = cron.New()
	taskEntries = map[string]cron.EntryID{}
	backupCronRunner = nil
	reconfigureTaskSchedule("library_scan")
	reconfigureTaskSchedule("metadata_refresh")
	t.Cleanup(func() {
		stopDatabaseBackupSchedule()
		cronRunner.Stop()
		appConfig = previousConfig
		cronRunner = previousRunner
		taskEntries = previousEntries
		backupCronRunner = previousBackup
		appScanner = previousScanner
		viper.Reset()
	})
	return path
}

func taskScheduleRequest(t *testing.T, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	updateTaskScheduleHandler(rec, readingPositionRequest(http.MethodPut, "/api/settings/tasks/"+id, body, map[string]string{"task": id}))
	return rec
}

func TestTaskSchedulesPreserveLegacyEnabledSchedulesAndReportServerTime(t *testing.T) {
	setupTaskScheduleTest(t)
	rec := httptest.NewRecorder()
	getTaskSchedulesHandler(rec, requestWithUser("/api/settings/tasks", &AppUser{ID: 1}))
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	var response struct {
		Tasks    []taskScheduleResponse `json:"tasks"`
		TimeZone string                 `json:"time_zone"`
		Offset   string                 `json:"zone_offset"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Tasks) != 3 || response.TimeZone == "" || response.Offset == "" {
		t.Fatalf("response %+v", response)
	}
	for _, task := range response.Tasks {
		if !task.Enabled || task.NextRun <= 0 || task.NextRunDisplay == "" {
			t.Fatalf("legacy schedule changed: %+v", task)
		}
	}
}

func TestTaskScheduleUpdatesLiveAndPersistsWithoutCancellingWork(t *testing.T) {
	path := setupTaskScheduleTest(t)
	original := taskEntries["library_scan"]
	mustExec(t, `INSERT INTO metadata_job(id,job_type,title,status,created_at) VALUES(500,'library_scan','Active scan','running',1)`)
	rec := taskScheduleRequest(t, "library_scan", `{"enabled":true,"cron":"15 2 * * *"}`)
	if rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	if taskEntries["library_scan"] == original || cronRunner.Entry(original).ID != 0 {
		t.Fatal("old timer was not replaced")
	}
	rec = taskScheduleRequest(t, "library_scan", `{"enabled":false,"cron":"15 2 * * *"}`)
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if _, ok := taskEntries["library_scan"]; ok {
		t.Fatal("disabled schedule still has a timer")
	}
	var status string
	_ = appDB.QueryRow(`SELECT status FROM metadata_job WHERE id=500`).Scan(&status)
	if status != "running" {
		t.Fatalf("disabling changed job: %s", status)
	}
	viper.Reset()
	viper.SetConfigFile(path)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	var restored config.Config
	if err := viper.Unmarshal(&restored); err != nil {
		t.Fatal(err)
	}
	if taskEnabled(restored.Tasks.LibraryScan) || restored.Tasks.LibraryScan.Cron != "15 2 * * *" || restored.Server.Port != "7777" || restored.Tasks.MetadataRefresh.Cron != "0 3 * * 0" {
		t.Fatalf("persistence %+v", restored.Tasks)
	}
}

func TestTaskScheduleRejectsInvalidChangesWithoutChangingFileOrTimers(t *testing.T) {
	for _, body := range []string{`{"enabled":true,"cron":""}`, `{"enabled":true,"cron":"* * * * 9"}`, `{"enabled":true,"cron":"0 0 31 2 *"}`, `{"enabled":true,"cron":"@daily"}`} {
		t.Run(body, func(t *testing.T) {
			path := setupTaskScheduleTest(t)
			before, _ := os.ReadFile(path)
			entry := taskEntries["library_scan"]
			rec := taskScheduleRequest(t, "library_scan", body)
			after, _ := os.ReadFile(path)
			if rec.Code != 400 || string(before) != string(after) || taskEntries["library_scan"] != entry {
				t.Fatalf("invalid schedule was applied: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestTaskSchedulePersistenceFailureLeavesRuntimeUnchanged(t *testing.T) {
	setupTaskScheduleTest(t)
	old := currentTaskSchedule("library_scan")
	entry := taskEntries["library_scan"]
	viper.SetConfigFile(t.TempDir()) // Writing a config file to a directory fails.
	rec := taskScheduleRequest(t, "library_scan", `{"enabled":true,"cron":"0 2 * * *"}`)
	if rec.Code != 500 || currentTaskSchedule("library_scan").Cron != old.Cron || taskEntries["library_scan"] != entry || viper.GetString("tasks.library_scan.cron") != old.Cron {
		t.Fatalf("failed persistence changed runtime: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBackupScheduleCompatibilityAndUnifiedSettings(t *testing.T) {
	setupTaskScheduleTest(t)
	rec := taskScheduleRequest(t, "database_backup", `{"enabled":false,"cron":"0 1 * * *","keep_last":7}`)
	if rec.Code != 200 || currentBackupSettings().KeepLast != 7 || backupCronRunner != nil {
		t.Fatalf("unified backup schedule: %d %s", rec.Code, rec.Body.String())
	}
	request := readingPositionRequest(http.MethodPut, "/api/settings/backups", `{"enabled":true,"cron":"0 2 * * *","keep_last":5}`, nil)
	rec = httptest.NewRecorder()
	updateBackupSettingsHandler(rec, request)
	task := currentTaskSchedule("database_backup")
	if rec.Code != 200 || !task.Enabled || task.Cron != "0 2 * * *" || task.KeepLast != 5 || backupCronRunner == nil {
		t.Fatalf("compatibility endpoint: %d %+v", rec.Code, task)
	}
}

func TestTaskRunNowWorksWithDisabledScheduleAndDeduplicatesScans(t *testing.T) {
	setupTaskScheduleTest(t)
	if rec := taskScheduleRequest(t, "library_scan", `{"enabled":false,"cron":"0 2 * * *"}`); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	mustExec(t, `INSERT INTO library_path(library_id,path) VALUES(1,?)`, t.TempDir())
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		runScheduledTaskHandler(rec, readingPositionRequest(http.MethodPost, "/run", "", map[string]string{"task": "library_scan"}))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("run now %d: %s", rec.Code, rec.Body.String())
		}
	}
	var count int
	_ = appDB.QueryRow(`SELECT count(*) FROM metadata_job WHERE job_type='library_scan' AND status='queued'`).Scan(&count)
	if count != 1 || currentTaskSchedule("library_scan").Enabled {
		t.Fatalf("manual run duplicated jobs or enabled schedule: %d", count)
	}
}

func TestMetadataRefreshDeduplicatesAndRecoversInterruptedJobs(t *testing.T) {
	setupTaskScheduleTest(t)
	mustExec(t, `INSERT INTO metadata_job(id,job_type,title,status,created_at) VALUES(500,'metadata_refresh','Refresh','running',1)`)
	job, err := queueMetadataRefreshJob("manual")
	if err != nil || job.ID != 500 {
		t.Fatalf("duplicate refresh: %+v %v", job, err)
	}
	recoverMetadataRefreshJobs()
	var status, reason string
	_ = appDB.QueryRow(`SELECT status,error FROM metadata_job WHERE id=500`).Scan(&status, &reason)
	if status != "failed" || !strings.Contains(reason, "restart") {
		t.Fatalf("recovery: %s %s", status, reason)
	}
}

func TestTaskScheduleEndpointsRejectUnknownTaskAndAnonymousAccess(t *testing.T) {
	setupTaskScheduleTest(t)
	if rec := taskScheduleRequest(t, "other", `{}`); rec.Code != 404 {
		t.Fatalf("unknown task: %d", rec.Code)
	}
	rec := httptest.NewRecorder()
	getTaskSchedulesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/settings/tasks", nil))
	if rec.Code != 403 {
		t.Fatalf("anonymous settings: %d", rec.Code)
	}
}

func TestMetadataRefreshRunNowCompletesAsAnActivityJob(t *testing.T) {
	setupTaskScheduleTest(t)
	mustExec(t, `UPDATE book_metadata SET title='Complete title',cover_path='existing.jpg'`)
	root := t.TempDir()
	appScanner = scanner.New(appDB.DB, root, root)
	rec := httptest.NewRecorder()
	runScheduledTaskHandler(rec, readingPositionRequest(http.MethodPost, "/run", "", map[string]string{"task": "metadata_refresh"}))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("metadata run: %d %s", rec.Code, rec.Body.String())
	}
	var job AdminJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var status string
		if err := appDB.QueryRow(`SELECT status FROM metadata_job WHERE id=?`, job.ID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "completed" {
			return
		}
		if status == "failed" {
			t.Fatal("metadata refresh failed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("metadata refresh did not finish")
}
