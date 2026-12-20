package main

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Привязка ПК по MAC-адресу — для общего образа (бездисковая загрузка).
//
//	Обычный режим: в agent.json лежат pc_id и токен, файл у каждого ПК свой.
//	Режим MAC: agent.json один на всех ("bind": "mac" и общий ключ образа). Лаунчер называет свой MAC,
//	сервер отвечает, какой это ПК, и выдаёт токен. Новую машину администратор один раз подтверждает в панели.
//
// MAC легко подделать, поэтому одного MAC мало: нужен ещё ключ образа. Токен режима MAC хранится отдельно
// от токена из файла — один ПК может загружаться и с диска, и по сети, режимы друг друга не сбивают.

const imageKeySetting = "image_key_hash"

func migrateMacBind() {
	ensureColumn("pcs", "mac_bound", "TEXT NOT NULL DEFAULT ''")      // подтверждённый MAC (поле mac — только для Wake-on-LAN)
	ensureColumn("pcs", "mac_token_hash", "TEXT NOT NULL DEFAULT ''") // токен, выданный при последней загрузке
}

type macWaiting struct {
	Host string
	Seen time.Time
}

var (
	macMu        sync.Mutex // список ожидающих и запись привязок: один MAC — один ПК
	macWait      = map[string]*macWaiting{}
	macWaitTTL   = time.Minute // лаунчер спрашивает каждые несколько секунд; выключили — исчезнет сам
	macWaitLimit = 300
)

// normMAC — единый вид AA:BB:CC:DD:EE:FF. Нулевые и групповые адреса не годятся.
func normMAC(s string) (string, bool) {
	b, err := parseMAC(s)
	if err != nil || b == [6]byte{} || b[0]&1 == 1 {
		return "", false
	}
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", b[0], b[1], b[2], b[3], b[4], b[5]), true
}

func macWaitCleanup() {
	for m, w := range macWait {
		if time.Since(w.Seen) > macWaitTTL {
			delete(macWait, m)
		}
	}
}

// agentIdentifyHandler — лаунчер из общего образа спрашивает, какой он ПК.
func agentIdentifyHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key  string   `json:"key"`
		MACs []string `json:"macs"`
		Host string   `json:"host"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	want := getSetting(imageKeySetting, "")
	if want == "" || req.Key == "" || subtle.ConstantTimeCompare([]byte(hashToken(req.Key)), []byte(want)) != 1 {
		writeErr(w, 403, "Ключ образа не подходит. Скачайте новый agent.json в панели: Зал → Компьютеры → «Общий образ»")
		return
	}
	macs := []string{}
	for _, s := range req.MACs {
		if m, ok := normMAC(s); ok && len(macs) < 8 {
			macs = append(macs, m)
		}
	}
	if len(macs) == 0 {
		writeErr(w, 400, "Не найден MAC-адрес сетевой карты")
		return
	}

	macMu.Lock()
	defer macMu.Unlock()
	var id int64
	var name string
	for _, m := range macs {
		var i int64
		var n string
		if db.QueryRow("SELECT id, name FROM pcs WHERE mac_bound = ?", m).Scan(&i, &n) != nil {
			continue
		}
		if id != 0 && id != i {
			writeErr(w, 409, "Сетевые карты этого компьютера привязаны к разным местам: «"+name+"» и «"+n+"»")
			return
		}
		id, name = i, n
	}
	macWaitCleanup()
	if id == 0 {
		if _, ok := macWait[macs[0]]; !ok && len(macWait) >= macWaitLimit {
			writeErr(w, 429, "Слишком много ожидающих компьютеров")
			return
		}
		host := []rune(strings.TrimSpace(req.Host))
		if len(host) > 60 {
			host = host[:60]
		}
		macWait[macs[0]] = &macWaiting{Host: string(host), Seen: time.Now()}
		writeJSON(w, 200, map[string]interface{}{"pending": true, "mac": macs[0]})
		return
	}
	secret := randomToken()
	if _, err := db.Exec("UPDATE pcs SET mac_token_hash = ? WHERE id = ?", hashToken(secret), id); err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	for _, m := range macs {
		delete(macWait, m)
	}
	writeJSON(w, 200, map[string]interface{}{"pc_id": id, "pc_name": name, "token": secret})
}

// macWaitingHandler — машины из общего образа, которые ждут подтверждения.
func macWaitingHandler(w http.ResponseWriter, r *http.Request) {
	macMu.Lock()
	macWaitCleanup()
	list := []map[string]string{}
	for m, x := range macWait {
		list = append(list, map[string]string{"mac": m, "host": x.Host})
	}
	macMu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i]["mac"] < list[j]["mac"] })
	writeJSON(w, 200, map[string]interface{}{"waiting": list, "image_key": getSetting(imageKeySetting, "") != ""})
}

// pcMacBindHandler — администратор подтвердил: этот MAC — этот ПК. MAC можно внести и заранее.
func pcMacBindHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		MAC string `json:"mac"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	mac, ok := normMAC(req.MAC)
	if !ok {
		writeErr(w, 400, "Некорректный MAC-адрес. Пример: AA:BB:CC:DD:EE:FF")
		return
	}
	macMu.Lock()
	defer macMu.Unlock()
	var name, kind string
	if db.QueryRow("SELECT name, kind FROM pcs WHERE id = ?", id).Scan(&name, &kind) != nil {
		writeErr(w, 404, "ПК не найден")
		return
	}
	if kind != KindPC {
		writeErr(w, 400, "По MAC привязываются только компьютеры; ТВ подключается по коду")
		return
	}
	var other string
	if db.QueryRow("SELECT name FROM pcs WHERE mac_bound = ? AND id <> ?", mac, id).Scan(&other) == nil {
		writeErr(w, 409, "Этот MAC уже привязан к «"+other+"». Сначала отвяжите его там.")
		return
	}
	// прежняя машина этого места теряет доступ; пустое поле Wake-on-LAN заполняем заодно
	if _, err := db.Exec("UPDATE pcs SET mac_bound = ?, mac_token_hash = '', mac = CASE WHEN mac = '' THEN ? ELSE mac END WHERE id = ?", mac, mac, id); err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	delete(macWait, mac)
	logAction(r, "pc_mac_bind", "«"+name+"» привязан по MAC "+mac)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// pcMacUnbindHandler — отвязать; токен из файла agent.json, если он есть, продолжает работать.
func pcMacUnbindHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	macMu.Lock()
	defer macMu.Unlock()
	res, err := db.Exec("UPDATE pcs SET mac_bound = '', mac_token_hash = '' WHERE id = ?", id)
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, 404, "ПК не найден")
		return
	}
	logAction(r, "pc_mac_unbind", "ПК #"+itoa(id)+" отвязан от MAC")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// imageKeyHandler — новый ключ общего образа. Прежний перестаёт работать; уже загруженные ПК
// продолжают работу со своими токенами до перезагрузки.
func imageKeyHandler(w http.ResponseWriter, r *http.Request) {
	key := randomToken()
	setSetting(imageKeySetting, hashToken(key))
	if getSetting(imageKeySetting, "") != hashToken(key) {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	logAction(r, "image_key", "Выпущен новый ключ общего образа")
	writeJSON(w, 200, map[string]string{"image_key": key})
}
