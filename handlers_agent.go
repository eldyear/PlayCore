package main

import "net/http"

// agentExitAuthHandler — пароль администратора для «выхода в Windows» с игрового ПК.
// Подходит пароль любого активного сотрудника с ролью администратора и выше.
func agentExitAuthHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if err := jsonDecode(r, &req); err != nil || req.Password == "" {
		writeErr(w, 400, "Укажите пароль")
		return
	}
	if !knownAgent(r) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	key := "exit|" + clientIP(r)
	if loginLimiter.blocked(key) {
		writeErr(w, 429, tooManyTries)
		return
	}
	// сначала читаем хеши, потом проверяем: bcrypt медленный и не должен держать БД
	rows, err := db.Query("SELECT password_hash FROM users WHERE role IN (?,?,?) AND active = 1", RoleAdmin, RoleOwner, RoleRoot)
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	var hashes []string
	for rows.Next() {
		var h string
		if rows.Scan(&h) == nil {
			hashes = append(hashes, h)
		}
	}
	rows.Close()
	for _, h := range hashes {
		if checkPassword(h, req.Password) {
			loginLimiter.reset(key)
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
	}
	loginLimiter.fail(key)
	writeErr(w, 401, "Неверный пароль")
}
