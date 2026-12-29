package main

import (
	_ "embed"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"easy_lock/vxpkg"
)

// Обновления лаунчера и сервера. Владелец загружает в панели подписанный пакет .vxu (scripts/release.sh).
//
// Лаунчер: пакет лежит на сервере и никому не раздаётся, пока владелец не выберет один ПК или все сразу.
// Забирает его служба-сторож на ПК, и только когда за ПК никто не играет. Не запустилась новая версия —
// сторож возвращает прежнюю и сообщает об ошибке; сам повторять не будет, пока владелец не нажмёт «Повторить».
// Общий образ (bind: mac) так не обновляется: после перезагрузки ПК снова получил бы старые файлы.
//
// Сервер — см. supervise.go.

//go:embed VERSION
var versionFile string

var version = strings.TrimSpace(versionFile)

const (
	maxUpdateSize    = 400 << 20
	launcherRollout  = "launcher_rollout" // версия, разрешённая всем ПК
	updaterSilentSec = 300                // сторож спрашивает раз в минуту
)

func migrateUpdates() {
	ensureColumn("pcs", "app_version", "TEXT NOT NULL DEFAULT ''")     // версия запущенного лаунчера
	ensureColumn("pcs", "app_image", "INTEGER NOT NULL DEFAULT 0")     // лаунчер работает из общего образа
	ensureColumn("pcs", "update_to", "TEXT NOT NULL DEFAULT ''")       // версия, разрешённая только этому ПК
	ensureColumn("pcs", "update_error", "TEXT NOT NULL DEFAULT ''")    // почему не установилась
	ensureColumn("pcs", "updater_seen", "BIGINT NOT NULL DEFAULT 0")   // когда спрашивала служба-сторож
	ensureColumn("pcs", "update_started", "BIGINT NOT NULL DEFAULT 0") // когда ПК начал скачивать пакет
}

func updatesDir() string   { return filepath.Join(dataDir(), "updates") }
func launcherPkg() string  { return filepath.Join(updatesDir(), "launcher.vxu") }
func serverUpload() string { return filepath.Join(updatesDir(), "server.vxu") }

// pkgCache — проверка пакета читает его целиком, поэтому результат помним, пока файл не изменился.
type pkgCache struct {
	mu   sync.Mutex
	mod  time.Time
	size int64
	head vxpkg.Header
	ok   bool
}

var launcherCache, serverCache pkgCache

func (c *pkgCache) get(path string) (vxpkg.Header, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return vxpkg.Header{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.mod.Equal(st.ModTime()) || c.size != st.Size() {
		h, _, err := vxpkg.Open(path)
		if err != nil {
			log.Printf("пакет обновления %s: %v", filepath.Base(path), err)
		}
		c.mod, c.size, c.head, c.ok = st.ModTime(), st.Size(), h, err == nil
	}
	return c.head, c.ok
}

// --- Панель ---

// updateUploadHandler принимает файл .vxu целиком в теле запроса. Загрузка ничего не устанавливает.
func updateUploadHandler(w http.ResponseWriter, r *http.Request) {
	if err := os.MkdirAll(updatesDir(), 0700); err != nil {
		writeErr(w, 500, "Не удалось создать папку обновлений")
		return
	}
	f, err := os.CreateTemp(updatesDir(), "upload-*.tmp")
	if err != nil {
		writeErr(w, 500, "Не удалось сохранить файл")
		return
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, r.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, 413, "Файл слишком большой")
			return
		}
		writeErr(w, 400, "Файл загружен не полностью")
		return
	}
	h, _, err := vxpkg.Open(f.Name())
	if err != nil {
		writeErr(w, 400, "Пакет не принят: "+err.Error())
		return
	}
	var dst string
	switch h.Kind {
	case vxpkg.KindLauncher:
		dst = launcherPkg()
	case serverKind():
		if !vxpkg.Newer(h.Version, version) {
			writeErr(w, 409, "Сервер уже версии "+version+", в пакете "+h.Version)
			return
		}
		dst = serverUpload()
	default:
		writeErr(w, 400, "Пакет для другой системы ("+h.Kind+"), этому серверу нужен "+serverKind())
		return
	}
	if err := os.Rename(f.Name(), dst); err != nil {
		writeErr(w, 500, "Файл занят, попробуйте через минуту")
		return
	}
	logAction(r, "update_upload", "Загружен пакет "+h.Kind+" "+h.Version)
	writeJSON(w, 200, map[string]string{"kind": h.Kind, "version": h.Version})
}

type pcUpdate struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	State   string `json:"state"` // current | off | wait | busy | installing | error | manual | silent | image
	Error   string `json:"error"`
}

func updatesGetHandler(w http.ResponseWriter, r *http.Request) {
	out := map[string]interface{}{
		"version": version, "platform": serverKind(), "supervised": supervised(),
		"server_error": readServerError(), "can_rollback": os.Getenv(envPackage) != "",
		"db_backup": db.driver != "postgres", "server": nil, "launcher": nil,
	}
	if h, ok := serverCache.get(serverUpload()); ok && vxpkg.Newer(h.Version, version) {
		out["server"] = h.Version
	}
	h, ok := launcherCache.get(launcherPkg())
	all := ok && getSetting(launcherRollout, "") == h.Version
	if ok {
		out["launcher"] = map[string]interface{}{"version": h.Version, "size": h.Size, "all": all}
	}
	rows, err := db.Query(`SELECT id, name, app_version, app_image, update_to, update_error, updater_seen, update_started,
		is_online, current_session_id, shell_ok FROM pcs WHERE kind = ? ORDER BY name`, KindPC)
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	now := nowUnix()
	list := []pcUpdate{}
	for rows.Next() {
		var p pcUpdate
		var to string
		var image, online, shell int
		var seen, started, session int64
		if rows.Scan(&p.ID, &p.Name, &p.Version, &image, &to, &p.Error, &seen, &started, &online, &session, &shell) != nil {
			continue
		}
		switch {
		case image == 1:
			p.State = "image"
		case ok && p.Version != "" && !vxpkg.Newer(h.Version, p.Version):
			p.State, p.Error = "current", ""
		case p.Version == "" && seen == 0:
			p.State = "manual"
		case online == 1 && now-seen > updaterSilentSec:
			p.State = "silent"
		case p.Error != "":
			p.State = "error"
		case !ok || (!all && to != h.Version):
			p.State = "off"
		case now-started < 300:
			p.State = "installing"
		case session > 0 || shell == 0:
			p.State = "busy"
		default:
			p.State = "wait"
		}
		list = append(list, p)
	}
	out["pcs"] = list
	writeJSON(w, 200, out)
}

// launcherRolloutHandler: {"pc_id": N} — только этому ПК, {"all": true} — всем, {"stop": true} — остановить раздачу.
func launcherRolloutHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID int64 `json:"pc_id"`
		All  bool  `json:"all"`
		Stop bool  `json:"stop"`
	}
	if err := jsonDecode(r, &req); err != nil || (req.PCID <= 0 && !req.All && !req.Stop) {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	h, ok := launcherCache.get(launcherPkg())
	if !ok {
		writeErr(w, 409, "Сначала загрузите пакет лаунчера")
		return
	}
	var detail string
	err := withTx(func(q Q) error {
		switch {
		case req.Stop:
			detail = "Раздача лаунчера остановлена"
			if err := putSetting(q, launcherRollout, ""); err != nil {
				return err
			}
			return run(q, "UPDATE pcs SET update_to = ''")
		case req.All:
			detail = "Лаунчер " + h.Version + " разрешён всем ПК"
			if err := putSetting(q, launcherRollout, h.Version); err != nil {
				return err
			}
			return run(q, "UPDATE pcs SET update_error = ''")
		}
		var name string
		if q.QueryRow("SELECT name FROM pcs WHERE id = ? AND kind = ?", req.PCID, KindPC).Scan(&name) != nil {
			return fail(404, "ПК не найден")
		}
		detail = "Лаунчер " + h.Version + " разрешён для «" + name + "»"
		return run(q, "UPDATE pcs SET update_to = ?, update_error = '' WHERE id = ?", h.Version, req.PCID)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "launcher_rollout", detail)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Служба-сторож на ПК ---

// launcherOffer — можно ли этому ПК прямо сейчас ставить пакет.
func launcherOffer(pcID int64, has string) (vxpkg.Header, bool) {
	h, ok := launcherCache.get(launcherPkg())
	if !ok || !vxpkg.Newer(h.Version, has) {
		return h, false
	}
	var to, updErr string
	var image, shell int
	var session int64
	if db.QueryRow("SELECT update_to, update_error, app_image, shell_ok, current_session_id FROM pcs WHERE id = ?", pcID).
		Scan(&to, &updErr, &image, &shell, &session) != nil {
		return h, false
	}
	if to != h.Version && getSetting(launcherRollout, "") != h.Version {
		return h, false
	}
	// играют, администратор вышел в Windows, прошлая попытка не удалась
	if updErr != "" || image == 1 || shell == 0 || session > 0 {
		return h, false
	}
	_, held := heldBooking(db, getSettings(), pcID, nowUnix()) // клиент вот-вот придёт
	return h, !held
}

func agentUpdateHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok || !checkPCAgentAuth(r, id) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	db.Exec("UPDATE pcs SET updater_seen = ? WHERE id = ?", nowUnix(), id)
	var tune string // служба 1.2.4+ включает или выключает настройку Windows по переключателю из панели
	db.QueryRow("SELECT win_tune FROM pcs WHERE id = ?", id).Scan(&tune)
	h, offer := launcherOffer(id, r.URL.Query().Get("v"))
	if !offer {
		writeJSON(w, 200, map[string]string{"version": "", "win_tune": tune})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"version": h.Version, "size": h.Size, "win_tune": tune})
}

func agentUpdateFileHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok || !checkPCAgentAuth(r, id) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	if _, offer := launcherOffer(id, r.URL.Query().Get("v")); !offer {
		writeErr(w, 409, "Обновление сейчас не разрешено")
		return
	}
	db.Exec("UPDATE pcs SET update_started = ? WHERE id = ?", nowUnix(), id)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, launcherPkg())
}

func agentUpdateResultHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok || !checkPCAgentAuth(r, id) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	var req struct {
		Version string `json:"version"`
		Error   string `json:"error"`
	}
	if err := jsonDecode(r, &req); err != nil || req.Version == "" || len(req.Version) > 20 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	msg := ""
	if req.Error != "" {
		e := []rune(req.Error)
		msg = req.Version + ": " + string(e[:min(len(e), 300)])
	}
	if _, err := db.Exec("UPDATE pcs SET update_error = ?, update_started = 0 WHERE id = ?", msg, id); err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	if msg != "" {
		log.Printf("ПК #%d: лаунчер не обновился — %s", id, msg)
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// noteAgentVersion запоминает версию лаунчера из заголовков опроса.
func noteAgentVersion(r *http.Request, pcID int64) {
	v := r.Header.Get("X-Vexel-Version")
	if v == "" || len(v) > 20 {
		return
	}
	image := boolToInt(r.Header.Get("X-Vexel-Image") == "1")
	db.Exec("UPDATE pcs SET app_version = ?, app_image = ? WHERE id = ? AND (app_version <> ? OR app_image <> ?)", v, image, pcID, v, image)
}

// --- Обновление самого сервера ---

func serverKind() string { return vxpkg.KindServer(runtime.GOOS, runtime.GOARCH) }

func serverApplyHandler(w http.ResponseWriter, r *http.Request) {
	if !supervised() {
		writeErr(w, 409, "Сервер запущен без сторожа и сам обновиться не может")
		return
	}
	h, ok := serverCache.get(serverUpload())
	if !ok || h.Kind != serverKind() || !vxpkg.Newer(h.Version, version) {
		writeErr(w, 409, "Сначала загрузите пакет сервера новее "+version)
		return
	}
	if err := backupBeforeUpdate(h.Version); err != nil {
		log.Printf("копия базы перед обновлением: %v", err)
		writeErr(w, 500, "Не удалось сделать копию базы, обновление отменено")
		return
	}
	dst := appliedPkg(h.Version)
	os.Remove(dst + badSuffix)
	if err := os.Rename(serverUpload(), dst); err != nil {
		writeErr(w, 500, "Не удалось подготовить пакет")
		return
	}
	clearServerError()
	logAction(r, "server_update", "Обновление сервера "+version+" → "+h.Version)
	writeJSON(w, 200, map[string]string{"version": h.Version})
	go requestRestart()
}

// serverRollbackHandler — вернуться с обновлённой версии на предыдущую. База остаётся как есть.
func serverRollbackHandler(w http.ResponseWriter, r *http.Request) {
	pkg := os.Getenv(envPackage)
	if !supervised() || pkg == "" {
		writeErr(w, 409, "Работает исходная версия, возвращаться не к чему")
		return
	}
	if err := os.Rename(pkg, pkg+badSuffix); err != nil {
		writeErr(w, 500, "Не удалось вернуть прежнюю версию")
		return
	}
	clearServerError()
	logAction(r, "server_rollback", "Возврат с версии "+version+" на предыдущую")
	writeJSON(w, 200, map[string]bool{"ok": true})
	go requestRestart()
}
