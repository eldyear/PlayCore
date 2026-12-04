package main

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// notifyTelegram отправляет сообщение в Telegram (если включено и настроено).
func notifyTelegram(text string) {
	s := getSettings()
	if !s.TelegramEnabled || s.TelegramBotToken == "" || s.TelegramChatID == "" {
		return
	}
	// Отправляем в фоне, чтобы не блокировать основной поток.
	go func() {
		if err := sendTelegram(s.TelegramBotToken, s.TelegramChatID, text); err != nil {
			log.Printf("telegram: %v", err)
		}
	}()
}

// tickNotifications — оповещения о низком остатке времени.
func tickNotifications() {
	s := getSettings()
	if !s.TelegramEnabled || s.TelegramBotToken == "" {
		return
	}
	threshold := s.NotifyLowMinutes * 60
	if threshold <= 0 {
		threshold = 300
	}
	now := nowUnix()

	rows, err := db.Query(`
		SELECT s.id, p.name, s.ends_at - ?
		FROM sessions s
		JOIN pcs p ON p.id = s.pc_id
		WHERE s.status = 'active' AND s.low_notified = 0 AND s.ends_at - ? <= ?`,
		now, now, threshold)
	if err != nil {
		return
	}

	type low struct {
		id        int64
		pcName    string
		remaining int64
	}
	var list []low
	for rows.Next() {
		var l low
		rows.Scan(&l.id, &l.pcName, &l.remaining)
		if l.remaining < 0 {
			l.remaining = 0
		}
		list = append(list, l)
	}
	rows.Close()

	for _, l := range list {
		notifyTelegram("⏰ " + l.pcName + ": осталось " + formatDuration(l.remaining) + " времени.")
		db.Exec("UPDATE sessions SET low_notified = 1 WHERE id = ?", l.id)
	}
}

// telegramTestHandler отправляет тестовое сообщение и честно сообщает результат.
func telegramTestHandler(w http.ResponseWriter, r *http.Request) {
	s := getSettings()
	if s.TelegramBotToken == "" || s.TelegramChatID == "" {
		writeErr(w, 400, "Сначала сохраните токен бота и Chat ID")
		return
	}
	if err := sendTelegram(s.TelegramBotToken, s.TelegramChatID, "✅ Vexel: тестовое уведомление подключено."); err != nil {
		writeErr(w, 502, "Telegram не принял сообщение: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func sendTelegram(token, chatID, msg string) error {
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.PostForm("https://api.telegram.org/bot"+token+"/sendMessage", url.Values{"chat_id": {chatID}, "text": {msg}})
	if err != nil {
		return errors.New("нет связи с api.telegram.org") // текст ошибки содержит токен
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("код " + strconv.Itoa(resp.StatusCode) + ", проверьте токен и Chat ID")
	}
	return nil
}
