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
	ensureColumn("pcs", "exit_hash", "TEXT NOT NULL DEFAULT ''") // пароль выхода ТВ; ТВ забирает его с /agent/status
}

type pairEntry struct {
	Device  string
	Kind    string // KindConsole или KindPC (мастер установки на Windows)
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
		Kind   string `json:"kind"` // приложение ТВ поле не присылает
	}
	if err := jsonDecode(r, &req); err != nil || !pairCode.MatchString(req.Code) {
		writeErr(w, 400, "Нужен код из 6 цифр")
		return
	}
	if req.Kind != KindPC {
		req.Kind = KindConsole
	}
	if d := []rune(req.Device); len(d) > 80 {
		req.Device = string(d[:80])
	}
	pairMu.Lock()
	defer pairMu.Unlock()
	pairCleanup()
	if p, ok := pairs[req.Code]; ok && (p.Device != req.Device || p.Kind != req.Kind) {
		writeErr(w, 409, "Код занят, нужен другой")
		return
	}
	if len(pairs) >= pairLimit {
		writeErr(w, 429, "Слишком много ожидающих устройств")
		return
	}
	if _, ok := pairs[req.Code]; !ok {
		pairs[req.Code] = &pairEntry{Device: req.Device, Kind: req.Kind, Created: time.Now()}
	}
	// по полю kind мастер установки понимает, что сервер умеет привязывать компьютеры
	writeJSON(w, 200, map[string]interface{}{"ok": true, "kind": req.Kind})
}

// agentPairPollHandler — устройство спрашивает, подтвердили ли код. Токен отдаётся один раз.
func agentPairPollHandler(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	pairMu.Lock()
	defer pairMu.Unlock()
	pairCleanup()
	p, ok := pairs[code]
	if !ok {
		writeErr(w, 404, "Код устарел, нужен новый")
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
			list = append(list, map[string]interface{}{"device": p.Device, "kind": p.Kind, "age": int64(time.Since(p.Created).Seconds())})
		}
	}
	writeJSON(w, 200, map[string]interface{}{"waiting": list})
}

// pcPairHandler — администратор подтверждает код с экрана ТВ или мастера установки для этого места.
// У консоли заодно задаётся аварийный пароль выхода; на ПК его вводят в самом мастере.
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
	var name, kind string
	if db.QueryRow("SELECT name, kind FROM pcs WHERE id = ?", id).Scan(&name, &kind) != nil {
		writeErr(w, 404, "Место не найдено")
		return
	}
	device := func() string { // вид ожидающего устройства; "" — кода нет
		pairMu.Lock()
		defer pairMu.Unlock()
		pairCleanup()
		if p, ok := pairs[req.Code]; ok && p.Token == "" {
			return p.Kind
		}
		return ""
	}()
	hash := ""
	switch {
	case device == KindPC && kind != KindPC:
		writeErr(w, 400, "«"+name+"» — консоль, а код показывает компьютер")
		return
	case device == KindConsole:
		if len(strings.TrimSpace(req.Password)) < 6 {
			writeErr(w, 400, "Задайте аварийный пароль выхода, не меньше 6 символов")
			return
		}
		hash = exitHash(req.Password) // медленно, поэтому без блокировки
	}
	pairMu.Lock()
	defer pairMu.Unlock()
	p, found := pairs[req.Code]
	if device == "" || !found || p.Token != "" || p.Kind != device {
		writeErr(w, 404, "Код не найден. Проверьте цифры на экране устройства — код живёт 15 минут.")
		return
	}
	secret := randomToken()
	if _, err := db.Exec("UPDATE pcs SET token_hash = ?, kind = ?, exit_hash = ? WHERE id = ?", hashToken(secret), device, hash, id); err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	p.PCID, p.PCName, p.Token, p.ExitHash = id, name, secret, hash
	if device == KindPC {
		logAction(r, "pc_pair", "Компьютер «"+p.Device+"» подключён как «"+name+"»")
	} else {
		logAction(r, "console_pair", "ТВ «"+p.Device+"» привязан к «"+name+"»")
	}
	writeJSON(w, 200, map[string]interface{}{"ok": true, "device": p.Device})
}

// pcExitPasswordHandler — новый аварийный пароль выхода для ТВ (если старый забыли).
// ТВ подхватывает его при следующем опросе статуса (раз в 3 секунды).
func pcExitPasswordHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := jsonDecode(r, &req); err != nil || len(strings.TrimSpace(req.Password)) < 6 {
		writeErr(w, 400, "Пароль выхода — не меньше 6 символов")
		return
	}
	var name, kind string
	if db.QueryRow("SELECT name, kind FROM pcs WHERE id = ?", id).Scan(&name, &kind) != nil {
		writeErr(w, 404, "Место не найдено")
		return
	}
	if kind != KindConsole {
		writeErr(w, 400, "Пароль выхода задаётся только у консолей")
		return
	}
	if _, err := db.Exec("UPDATE pcs SET exit_hash = ? WHERE id = ?", exitHash(req.Password), id); err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	logAction(r, "console_exit_password", "Новый пароль выхода ТВ у «"+name+"»")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func validKind(k string) bool { return k == KindPC || k == KindConsole }
