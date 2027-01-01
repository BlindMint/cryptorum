package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

const (
	appThemeSettingsKey         = "app_theme"
	notificationPrefsSettingID  = "notification_preferences"
	sidebarDividersSettingKey   = "sidebar_dividers"
	maxThemeSettingsBodyBytes   = 8 << 20 // 8 MiB to accommodate optional custom background images
	maxNotifPrefsBodyBytes      = 64 << 10
	maxSidebarDividersBodyBytes = 64 << 10
)

func loadJSONAppSetting(key string) (map[string]interface{}, error) {
	var raw string
	err := appDB.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, nil
	}
	return parsed, nil
}

func saveJSONAppSetting(key string, payload map[string]interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = appDB.Exec(`INSERT OR REPLACE INTO app_settings (key, value) VALUES (?, ?)`, key, string(data))
	return err
}

func getThemeSettingsHandler(w http.ResponseWriter, r *http.Request) {
	theme, err := loadJSONAppSetting(appThemeSettingsKey)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load theme settings")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"theme": theme,
	})
}

func updateThemeSettingsHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxThemeSettingsBodyBytes)
	var req struct {
		Theme map[string]interface{} `json:"theme"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Theme == nil {
		errorResponse(w, http.StatusBadRequest, "Invalid theme settings payload")
		return
	}
	if err := saveJSONAppSetting(appThemeSettingsKey, req.Theme); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to save theme settings")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"status": "ok",
		"theme":  req.Theme,
	})
}

func getNotificationPreferencesHandler(w http.ResponseWriter, r *http.Request) {
	prefs, err := loadJSONAppSetting(notificationPrefsSettingID)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load notification preferences")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"preferences": prefs,
	})
}

func updateNotificationPreferencesHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxNotifPrefsBodyBytes)
	var req struct {
		Preferences map[string]interface{} `json:"preferences"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Preferences == nil {
		errorResponse(w, http.StatusBadRequest, "Invalid notification preferences payload")
		return
	}
	if err := saveJSONAppSetting(notificationPrefsSettingID, req.Preferences); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to save notification preferences")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"status":      "ok",
		"preferences": req.Preferences,
	})
}

func getSidebarDividersHandler(w http.ResponseWriter, r *http.Request) {
	dividers, err := loadJSONAppSetting(sidebarDividersSettingKey)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to load sidebar dividers")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"dividers": dividers,
	})
}

func updateSidebarDividersHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSidebarDividersBodyBytes)
	var req struct {
		Dividers map[string]interface{} `json:"dividers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Dividers == nil {
		errorResponse(w, http.StatusBadRequest, "Invalid sidebar dividers payload")
		return
	}
	if err := saveJSONAppSetting(sidebarDividersSettingKey, req.Dividers); err != nil {
		errorResponse(w, http.StatusInternalServerError, "Failed to save sidebar dividers")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]interface{}{
		"status":   "ok",
		"dividers": req.Dividers,
	})
}
