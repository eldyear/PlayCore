package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/pbkdf2"
)

// Консоли (PlayStation, Xbox) на Android TV.
//   - Место в зале с kind = "console": та же зона, цена, брони, бонусы, но без «железа» ПК.
//   - Приложение Vexel TV на телевизоре опрашивает /agent/status, как лаунчер на ПК.
//   - Привязка без ввода токена: ТВ показывает 6 цифр, администратор вводит их у нужного места
//     в панели и задаёт аварийный пароль выхода. ТВ забирает токен и хеш пароля сам.

const (
	KindPC      = "pc"
	KindConsole = "console"
)

func migrateConsoles() {
	ensureColumn("pcs", "kind", "TEXT NOT NULL DEFAULT 'pc'")
}

type pairEntry struct {
	Device  string
	Created time.Time
	// заполняется, когда администратор подтвердил код
	PCID     int64
	PCName   string
	Token    string
	ExitHash string // pbkdf2-sha256$итерации$соль$хеш аварийного пароля
}

var (
	pairMu    sync.Mutex
	pairs     = map[string]*pairEntry{}
	pairCode  = regexp.MustCompile(`^[0-9]{6}$`)
	pairTTL   = 15 * time.Minute
	pairLimit = 200
)

func pairCleanup() {
	for c, p := range pairs {
		if time.Since(p.Created) > pairTTL {
			delete(pairs, c)
		}
	}
}

// exitHash — хеш аварийного пароля для проверки на ТВ без сервера.
func exitHash(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	const iter = 120000
	key := pbkdf2.Key([]byte(password), salt, iter, 32, sha256.New)
	return "pbkdf2-sha256$" + itoa(iter) + "$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(key)
}

// agentPairStartHandler — ТВ показывает код и ждёт подтверждения.
func agentPairStartHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code   string `json:"code"`
		Device string `json:"device"`
	}
	if err := jsonDecode(r, &req); err != nil || !pairCode.MatchString(req.Code) {
		writeErr(w, 400, "Нужен код из 6 цифр")
		return
	}
	if len(req.Device) > 80 {
		req.Device = req.Device[:80]
	}
	pairMu.Lock()
	defer pairMu.Unlock()
	pairCleanup()
	if p, ok := pairs[req.Code]; ok && p.Device != req.Device {
		writeErr(w, 409, "Код занят, ТВ выберет другой")
		return
	}
	if len(pairs) >= pairLimit {
		writeErr(w, 429, "Слишком много ожидающих устройств")
		return
	}
	if _, ok := pairs[req.Code]; !ok {
		pairs[req.Code] = &pairEntry{Device: req.Device, Created: time.Now()}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// agentPairPollHandler — ТВ спрашивает, подтвердили ли код. Токен отдаётся один раз.
func agentPairPollHandler(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	pairMu.Lock()
	defer pairMu.Unlock()
	pairCleanup()
	p, ok := pairs[code]
	if !ok {
		writeErr(w, 404, "Код устарел — ТВ покажет новый")
		return
	}
	if p.Token == "" {
		writeJSON(w, 200, map[string]bool{"pending": true})
		return
	}
	delete(pairs, code)
	writeJSON(w, 200, map[string]interface{}{"pc_id": p.PCID, "pc_name": p.PCName, "token": p.Token, "exit_hash": p.ExitHash})
}

// pairListHandler — какие ТВ сейчас ждут привязки (для подсказки в панели).
func pairListHandler(w http.ResponseWriter, r *http.Request) {
	pairMu.Lock()
	defer pairMu.Unlock()
	pairCleanup()
	list := []map[string]interface{}{}
	for _, p := range pairs {
		if p.Token == "" {
			list = append(list, map[string]interface{}{"device": p.Device, "age": int64(time.Since(p.Created).Seconds())})
		}
	}
	writeJSON(w, 200, map[string]interface{}{"waiting": list})
}

// pcPairHandler — администратор подтверждает код с экрана ТВ для этого места.
func pcPairHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	req.Code = strings.ReplaceAll(strings.TrimSpace(req.Code), " ", "")
	if len(strings.TrimSpace(req.Password)) < 6 {
		writeErr(w, 400, "Задайте аварийный пароль выхода, не меньше 6 символов")
		return
	}
	var name string
	if db.QueryRow("SELECT name FROM pcs WHERE id = ?", id).Scan(&name) != nil {
		writeErr(w, 404, "Место не найдено")
		return
	}
	hash := exitHash(req.Password) // медленно: до блокировки
	pairMu.Lock()
	defer pairMu.Unlock()
	pairCleanup()
	p, found := pairs[req.Code]
	if !found || p.Token != "" {
		writeErr(w, 404, "Код не найден. Проверьте цифры на экране ТВ — код живёт 15 минут.")
		return
	}
	secret := randomToken()
	if _, err := db.Exec("UPDATE pcs SET token_hash = ?, kind = ? WHERE id = ?", hashToken(secret), KindConsole, id); err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	p.PCID, p.PCName, p.Token, p.ExitHash = id, name, secret, hash
	logAction(r, "console_pair", "ТВ «"+p.Device+"» привязан к «"+name+"»")
	writeJSON(w, 200, map[string]interface{}{"ok": true, "device": p.Device})
}

func validKind(k string) bool { return k == KindPC || k == KindConsole }
