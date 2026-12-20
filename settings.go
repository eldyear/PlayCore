package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
)

func getSettings() Settings { return loadSettings(db) }

// noShowMode — режим предоплаты при неявке (старая настройка booking_noshow_refund тоже понимается).
func noShowMode(m map[string]string) string {
	switch m["booking_noshow_mode"] {
	case NoShowKeep, NoShowRefund, NoShowFee:
		return m["booking_noshow_mode"]
	}
	if m["booking_noshow_refund"] == "1" {
		return NoShowRefund
	}
	return NoShowKeep
}

// loadSettings читает все настройки одним запросом (внутри транзакции передавать её Q).
func loadSettings(q Q) Settings {
	m := map[string]string{}
	if rows, err := q.Query("SELECT key, value FROM settings"); err == nil {
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				m[k] = v
			}
		}
		rows.Close()
	}
	str := func(key, def string) string {
		if m[key] == "" {
			return def
		}
		return m[key]
	}
	num := func(key string, def float64) float64 {
		if f, err := strconv.ParseFloat(m[key], 64); err == nil {
			return f
		}
		return def
	}
	flag := func(key string, def bool) bool {
		if m[key] == "" {
			return def
		}
		return m[key] == "1" || m[key] == "true"
	}
	return Settings{
		ClubName:           str("club_name", "Game Club"),
		Currency:           str("currency", "KGS"),
		DefaultPricePerMin: num("default_price_per_minute", 1),
		MaxMinutes:         int64(num("max_minutes", 0)),
		BonusRate:          num("bonus_rate", 0.05),
		RequireShift:       flag("require_shift", true),
		TelegramEnabled:    flag("telegram_enabled", false),
		TelegramBotToken:   m["telegram_bot_token"],
		TelegramChatID:     m["telegram_chat_id"],
		NotifyLowMinutes:   int64(num("notify_low_minutes", 5)),
		DurationPresets:    parsePresets(m["duration_presets"]),
		GridCols:           int64(num("grid_cols", 11)),
		Walls:              parseWalls(m["walls"]),

		BookingHoldMinutes:   int64(num("booking_hold_minutes", 15)),
		BookingNoShowMinutes: int64(num("booking_noshow_minutes", 20)),
		BookingNoShowMode:    noShowMode(m),
		BookingNoShowFee:     num("booking_noshow_fee", 0),
		CloseGamesMinutes:    int64(num("close_games_minutes", 5)),
	}
}

var defaultDurationPresets = []DurationPreset{
	{Label: "1 час", Minutes: 60},
	{Label: "1.5 часа", Minutes: 90},
	{Label: "2 часа", Minutes: 120},
	{Label: "3 часа", Minutes: 180},
}

func parseWalls(v string) []int64 {
	list := []int64{}
	json.Unmarshal([]byte(v), &list)
	return list
}

func parsePresets(v string) []DurationPreset {
	if v == "" {
		return defaultDurationPresets
	}
	var list []DurationPreset
	if err := json.Unmarshal([]byte(v), &list); err != nil || len(list) == 0 {
		return defaultDurationPresets
	}
	return list
}

func getSetting(key, def string) string {
	var v string
	err := db.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if err != nil || v == "" {
		return def
	}
	return v
}

func getSettingInt64(key string, def int64) int64 {
	v := getSetting(key, "")
	if v == "" {
		return def
	}
	i, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return i
}

func setSetting(key, value string) { putSetting(db, key, value) }

func putSetting(q Q, key, value string) error {
	return run(q, "INSERT INTO settings (key, value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
}

func seedSettings() {
	if getSetting("default_price_per_minute", "") == "" {
		if p, err := strconv.ParseFloat(os.Getenv("DEFAULT_PRICE"), 64); err == nil {
			setSetting("default_price_per_minute", strconv.FormatFloat(p, 'f', -1, 64))
		}
	}
	if getSetting("max_minutes", "") == "" {
		if m, err := strconv.Atoi(os.Getenv("MAX_MINUTES")); err == nil {
			setSetting("max_minutes", strconv.Itoa(m))
		}
	}
	if getSetting("club_name", "") == "" {
		setSetting("club_name", os.Getenv("CLUB_NAME"))
	}
	if getSetting("currency", "") == "" {
		setSetting("currency", os.Getenv("CURRENCY"))
	}
	if getSetting("require_shift", "") == "" {
		setSetting("require_shift", envBool("REQUIRE_SHIFT", true))
	}
	if getSetting("telegram_bot_token", "") == "" {
		setSetting("telegram_bot_token", os.Getenv("TELEGRAM_BOT_TOKEN"))
	}
	if getSetting("telegram_chat_id", "") == "" {
		setSetting("telegram_chat_id", os.Getenv("TELEGRAM_CHAT_ID"))
	}
	if getSetting("notify_low_minutes", "") == "" {
		if m, err := strconv.Atoi(os.Getenv("NOTIFY_LOW_MINUTES")); err == nil {
			setSetting("notify_low_minutes", strconv.Itoa(m))
		}
	}
	if getSetting("duration_presets", "") == "" {
		if b, err := json.Marshal(defaultDurationPresets); err == nil {
			setSetting("duration_presets", string(b))
		}
	}
}

func envBool(key string, def bool) string {
	v := os.Getenv(key)
	if v == "" {
		if def {
			return "1"
		}
		return "0"
	}
	if v == "1" || v == "true" || v == "yes" {
		return "1"
	}
	return "0"
}

func settingsGetHandler(w http.ResponseWriter, r *http.Request) {
	s := getSettings()
	// токен бота — только владельцу
	if u := currentUser(r); u == nil || roleLevel(u.Role) < roleLevel(RoleOwner) {
		s.TelegramBotToken, s.TelegramChatID = "", ""
	}
	writeJSON(w, 200, s)
}

// mapSettingsHandler — сетка и стены карты зала (общие для всех рабочих мест).
func mapSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GridCols int64           `json:"grid_cols"`
		Walls    []int64         `json:"walls"`
		Layout   map[int64]int64 `json:"layout"` // id ПК → позиция (при смене числа колонок)
	}
	if err := jsonDecode(r, &req); err != nil || req.GridCols < 4 || req.GridCols > 20 || len(req.Walls) > 2000 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if req.Walls == nil {
		req.Walls = []int64{}
	}
	walls, _ := json.Marshal(req.Walls)
	err := withTx(func(q Q) error {
		for id, pos := range req.Layout {
			if err := run(q, "UPDATE pcs SET layout = ? WHERE id = ?", pos, id); err != nil {
				return err
			}
		}
		if err := putSetting(q, "grid_cols", itoa(req.GridCols)); err != nil {
			return err
		}
		return putSetting(q, "walls", string(walls))
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func settingsPutHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClubName           *string           `json:"club_name"`
		Currency           *string           `json:"currency"`
		DefaultPricePerMin *float64          `json:"default_price_per_minute"`
		MaxMinutes         *int64            `json:"max_minutes"`
		BonusRate          *float64          `json:"bonus_rate"`
		RequireShift       *bool             `json:"require_shift"`
		TelegramEnabled    *bool             `json:"telegram_enabled"`
		TelegramBotToken   *string           `json:"telegram_bot_token"`
		TelegramChatID     *string           `json:"telegram_chat_id"`
		NotifyLowMinutes   *int64            `json:"notify_low_minutes"`
		DurationPresets    *[]DurationPreset `json:"duration_presets"`

		BookingHoldMinutes   *int64   `json:"booking_hold_minutes"`
		BookingNoShowMinutes *int64   `json:"booking_noshow_minutes"`
		BookingNoShowMode    *string  `json:"booking_noshow_mode"`
		BookingNoShowFee     *float64 `json:"booking_noshow_fee"`
		CloseGamesMinutes    *int64   `json:"close_games_minutes"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if (req.DefaultPricePerMin != nil && *req.DefaultPricePerMin <= 0) ||
		(req.BonusRate != nil && (*req.BonusRate < 0 || *req.BonusRate > 1)) ||
		(req.MaxMinutes != nil && *req.MaxMinutes < 0) {
		writeErr(w, 400, "Проверьте цену (больше 0), бонусную ставку (0–1) и лимит")
		return
	}
	if req.ClubName != nil {
		setSetting("club_name", *req.ClubName)
	}
	if req.Currency != nil {
		setSetting("currency", *req.Currency)
	}
	if req.DefaultPricePerMin != nil {
		setSetting("default_price_per_minute", strconv.FormatFloat(*req.DefaultPricePerMin, 'f', -1, 64))
	}
	if req.MaxMinutes != nil {
		setSetting("max_minutes", strconv.FormatInt(*req.MaxMinutes, 10))
	}
	if req.BonusRate != nil {
		setSetting("bonus_rate", strconv.FormatFloat(*req.BonusRate, 'f', -1, 64))
	}
	if req.RequireShift != nil {
		setSetting("require_shift", boolStr(*req.RequireShift))
	}
	if req.TelegramEnabled != nil {
		setSetting("telegram_enabled", boolStr(*req.TelegramEnabled))
	}
	if req.TelegramBotToken != nil {
		setSetting("telegram_bot_token", *req.TelegramBotToken)
	}
	if req.TelegramChatID != nil {
		setSetting("telegram_chat_id", *req.TelegramChatID)
	}
	if req.NotifyLowMinutes != nil {
		setSetting("notify_low_minutes", strconv.FormatInt(*req.NotifyLowMinutes, 10))
	}
	if req.DurationPresets != nil {
		if b, err := json.Marshal(*req.DurationPresets); err == nil {
			setSetting("duration_presets", string(b))
		}
	}
	for key, v := range map[string]*int64{"booking_hold_minutes": req.BookingHoldMinutes, "booking_noshow_minutes": req.BookingNoShowMinutes,
		"close_games_minutes": req.CloseGamesMinutes} {
		if v != nil && *v >= 0 && *v <= 24*60 {
			setSetting(key, strconv.FormatInt(*v, 10))
		}
	}
	if req.BookingNoShowMode != nil {
		switch *req.BookingNoShowMode {
		case NoShowKeep, NoShowRefund, NoShowFee:
			setSetting("booking_noshow_mode", *req.BookingNoShowMode)
		}
	}
	if req.BookingNoShowFee != nil && *req.BookingNoShowFee >= 0 {
		setSetting("booking_noshow_fee", strconv.FormatFloat(*req.BookingNoShowFee, 'f', -1, 64))
	}
	logAction(r, "settings_update", "Настройки обновлены")
	writeJSON(w, 200, getSettings())
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
