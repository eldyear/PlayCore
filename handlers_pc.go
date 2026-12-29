package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
)

// --- Список ПК с вычисляемым статусом ---

func pcsListHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
		SELECT p.id, p.name, p.zone, p.zone_id, p.tariff_id, p.status, p.current_session_id, p.is_online, p.last_seen, p.notes,
			p.layout, p.comment, p.cpu, p.ram, p.gpu, p.maintenance, p.mac, p.mac_bound, p.disks, p.shell_ok, p.kind, p.win_state, p.win_tune,
			COALESCE(s.id,0), COALESCE(s.ends_at,0), COALESCE(s.started_at,0), COALESCE(s.client_id,0), COALESCE(c.name,''),
			COALESCE(s.status,''), COALESCE(s.paused_at,0), COALESCE(s.open,0), COALESCE(s.paused_total,0)
		FROM pcs p
		LEFT JOIN sessions s ON s.id = p.current_session_id AND s.status IN ('active','paused')
		LEFT JOIN clients c ON c.id = s.client_id
		ORDER BY p.id`)
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()

	now := nowUnix()
	list := []PC{}
	for rows.Next() {
		var p PC
		var sessID, endsAt, startedAt, clientID, pausedAt, pausedTotal int64
		var clientName, sessStatus string
		var isOnline, maintenance, shellOk, sessionOpen int
		var disksJSON, winJSON string
		rows.Scan(&p.ID, &p.Name, &p.Zone, &p.ZoneID, &p.TariffID, &p.Status, &p.CurrentSessionID, &isOnline, &p.LastSeen, &p.Notes,
			&p.Layout, &p.Comment, &p.CPU, &p.RAM, &p.GPU, &maintenance, &p.MAC, &p.MACBound, &disksJSON, &shellOk, &p.Kind, &winJSON, &p.WinTune,
			&sessID, &endsAt, &startedAt, &clientID, &clientName, &sessStatus, &pausedAt, &sessionOpen, &pausedTotal)
		p.IsOnline = isOnline == 1
		p.Maintenance = maintenance == 1
		p.ShellOk = shellOk == 1
		p.SessionOpen = sessionOpen == 1
		p.Disks = parseDisks(disksJSON)
		p.Windows = parseWindows(winJSON)

		if p.Maintenance && sessID == 0 {
			p.Status = PCStatusMaintenance
			p.CurrentSessionID = 0
		} else if sessID > 0 {
			p.CurrentSessionID = sessID
			p.Status = PCStatusBusy
			p.SessionStartedAt = startedAt
			end := now
			if sessStatus == SessionPaused {
				end = pausedAt
			}
			p.ElapsedSeconds = max(0, end-startedAt-pausedTotal)
			p.ClientName = clientName
			p.SessionPaused = sessStatus == SessionPaused
			var rem int64
			if sessStatus == SessionPaused {
				rem = endsAt - pausedAt
			} else {
				rem = endsAt - now
			}
			if rem < 0 {
				rem = 0
			}
			p.RemainingSeconds = rem
		} else {
			p.CurrentSessionID = 0
			if p.IsOnline {
				p.Status = PCStatusFree
			} else {
				p.Status = PCStatusOffline
			}
		}
		list = append(list, p)
	}

	// последний завершённый сеанс по каждому ПК (для показа суммы на карточке)
	lastRows, err := db.Query(`
		SELECT s.pc_id, COALESCE(s.final_amount,0), COALESCE(s.final_seconds,0), s.ended_at
		FROM sessions s
		JOIN (SELECT pc_id, MAX(id) mid FROM sessions WHERE status = 'ended' GROUP BY pc_id) m ON m.mid = s.id`)
	if err == nil {
		type last struct {
			amount  float64
			seconds int64
			endedAt int64
		}
		lastMap := map[int64]last{}
		for lastRows.Next() {
			var pcID int64
			var l last
			lastRows.Scan(&pcID, &l.amount, &l.seconds, &l.endedAt)
			lastMap[pcID] = l
		}
		lastRows.Close()
		for i := range list {
			if l, ok := lastMap[list[i].ID]; ok {
				list[i].LastSessionAmount = l.amount
				list[i].LastSessionSeconds = l.seconds
				list[i].LastSessionEndedAt = l.endedAt
			}
		}
	}

	sameIPIssues(list)
	writeJSON(w, 200, map[string]interface{}{"pcs": list})
}

// --- Создание ПК ---

func pcCreateHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Zone     string `json:"zone"`
		ZoneID   int64  `json:"zone_id"`
		TariffID int64  `json:"tariff_id"`
		Notes    string `json:"notes"`
		MAC      string `json:"mac"`
		Kind     string `json:"kind"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !validKind(req.Kind) {
		req.Kind = KindPC
	}
	if req.Name == "" {
		writeErr(w, 400, "Укажите название ПК")
		return
	}
	z, err := resolveZone(db, req.ZoneID, req.Zone)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	secret := randomToken()
	id, err := insertID(
		"INSERT INTO pcs (name, zone, zone_id, tariff_id, notes, token_hash, mac, kind) VALUES (?,?,?,?,?,?,?,?)",
		req.Name, z.Name, z.ID, req.TariffID, req.Notes, hashToken(secret), req.MAC, req.Kind,
	)
	if err != nil {
		writeErr(w, 500, "Ошибка создания")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"id": id, "agent_token": secret})
}

// --- Перевыпуск токена агента для ПК ---

func pcRotateTokenHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	secret := randomToken()
	res, err := db.Exec("UPDATE pcs SET token_hash = ? WHERE id = ?", hashToken(secret), id)
	if err != nil {
		writeErr(w, 500, "Ошибка")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, 404, "ПК не найден")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"agent_token": secret})
}

// --- Обновление ПК ---

func pcUpdateHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Name     *string `json:"name"`
		Zone     *string `json:"zone"`
		ZoneID   *int64  `json:"zone_id"`
		Kind     *string `json:"kind"`
		TariffID *int64  `json:"tariff_id"`
		Notes    *string `json:"notes"`
		Comment  *string `json:"comment"`
		CPU      *string `json:"cpu"`
		RAM      *string `json:"ram"`
		GPU      *string `json:"gpu"`
		Layout   *int64  `json:"layout"`
		MAC      *string `json:"mac"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if req.Kind != nil && validKind(*req.Kind) {
		db.Exec("UPDATE pcs SET kind = ? WHERE id = ?", *req.Kind, id)
	}
	if req.Name != nil {
		db.Exec("UPDATE pcs SET name = ? WHERE id = ?", *req.Name, id)
	}
	if req.ZoneID != nil || req.Zone != nil {
		var zid int64
		var name string
		if req.ZoneID != nil {
			zid = *req.ZoneID
		}
		if req.Zone != nil {
			name = *req.Zone
		}
		z, err := resolveZone(db, zid, name)
		if err != nil {
			writeAPIErr(w, err)
			return
		}
		db.Exec("UPDATE pcs SET zone = ?, zone_id = ? WHERE id = ?", z.Name, z.ID, id)
	}
	if req.TariffID != nil {
		db.Exec("UPDATE pcs SET tariff_id = ? WHERE id = ?", *req.TariffID, id)
	}
	if req.Notes != nil {
		db.Exec("UPDATE pcs SET notes = ? WHERE id = ?", *req.Notes, id)
	}
	if req.Comment != nil {
		db.Exec("UPDATE pcs SET comment = ? WHERE id = ?", *req.Comment, id)
	}
	if req.CPU != nil {
		db.Exec("UPDATE pcs SET cpu = ? WHERE id = ?", *req.CPU, id)
	}
	if req.RAM != nil {
		db.Exec("UPDATE pcs SET ram = ? WHERE id = ?", *req.RAM, id)
	}
	if req.GPU != nil {
		db.Exec("UPDATE pcs SET gpu = ? WHERE id = ?", *req.GPU, id)
	}
	if req.Layout != nil {
		db.Exec("UPDATE pcs SET layout = ? WHERE id = ?", *req.Layout, id)
	}
	if req.MAC != nil {
		db.Exec("UPDATE pcs SET mac = ? WHERE id = ?", *req.MAC, id)
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Режим обслуживания ПК ---

func pcMaintenanceHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Maintenance *bool `json:"maintenance"`
	}
	if err := jsonDecode(r, &req); err != nil || req.Maintenance == nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if *req.Maintenance {
		// нельзя перевести в обслуживание ПК с активной сессией
		var active int
		db.QueryRow("SELECT COUNT(*) FROM sessions WHERE pc_id = ? AND status IN ('active','paused')", id).Scan(&active)
		if active > 0 {
			writeErr(w, 400, "Завершите сессию перед переводом в обслуживание")
			return
		}
	}
	res, err := db.Exec("UPDATE pcs SET maintenance = ? WHERE id = ?", boolToInt(*req.Maintenance), id)
	if err != nil {
		writeErr(w, 500, "Ошибка")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, 404, "ПК не найден")
		return
	}
	if *req.Maintenance {
		logAction(r, "pc_maintenance", "ПК #"+itoa(id)+" переведён в обслуживание")
	} else {
		logAction(r, "pc_maintenance", "ПК #"+itoa(id)+" возвращён из обслуживания")
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Wake-on-LAN ---

func pcWakeHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var mac string
	if err := db.QueryRow("SELECT mac FROM pcs WHERE id = ?", id).Scan(&mac); err != nil {
		writeErr(w, 404, "ПК не найден")
		return
	}
	if mac == "" {
		writeErr(w, 400, "У ПК не задан MAC-адрес для Wake-on-LAN")
		return
	}
	if err := sendWOL(mac); err != nil {
		writeErr(w, 500, "Ошибка отправки Wake-on-LAN: "+err.Error())
		return
	}
	logAction(r, "pc_wake", "Wake-on-LAN для ПК #"+itoa(id)+" ("+mac+")")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// pcLayoutHandler — смена позиции ПК на карте (drag-and-drop).
func pcLayoutHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Layout int64 `json:"layout"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	db.Exec("UPDATE pcs SET layout = ? WHERE id = ?", req.Layout, id)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Удаление ПК ---

func pcDeleteHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var active int
	db.QueryRow("SELECT COUNT(*) FROM sessions WHERE pc_id = ? AND status IN ('active','paused')", id).Scan(&active)
	if active > 0 {
		writeErr(w, 400, "Нельзя удалить ПК с активной сессией")
		return
	}
	db.Exec("DELETE FROM pcs WHERE id = ?", id)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Публичный статус для агента на ПК ---

func agentStatusHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	if !checkPCAgentAuth(r, id) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}

	noteAgentVersion(r, id)

	var p PC
	var isOnline int
	var exitHashStored string
	err := db.QueryRow("SELECT id, name, zone, current_session_id, is_online, exit_hash FROM pcs WHERE id = ?", id).
		Scan(&p.ID, &p.Name, &p.Zone, &p.CurrentSessionID, &isOnline, &exitHashStored)
	if err == sql.ErrNoRows {
		writeErr(w, 404, "ПК не найден")
		return
	}
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	p.IsOnline = isOnline == 1

	status := AgentStatus{
		PCID:              p.ID,
		PCName:            p.Name,
		Zone:              p.Zone,
		ClubName:          getSettings().ClubName,
		Locked:            true,
		ServerTime:        nowUnix(),
		BackgroundVersion: getSettingInt64("background_version", 0),
		CloseGamesMinutes: getSettings().CloseGamesMinutes,
		Commands:          []PendingCommand{},
		Messages:          []PendingMessage{},
		ExitHash:          exitHashStored,
	}

	if p.CurrentSessionID > 0 {
		var endsAt, startedAt, pausedAt, clientID int64
		var sessStatus, clientName string
		var clientBalance float64
		var clientBonus int64
		var open int
		err := db.QueryRow(`
			SELECT s.ends_at, s.started_at + COALESCE(s.paused_total,0), s.paused_at, s.status, s.client_id, COALESCE(c.name,''), COALESCE(c.balance,0), COALESCE(c.bonus_points,0), COALESCE(s.open,0)
			FROM sessions s LEFT JOIN clients c ON c.id = s.client_id
			WHERE s.id = ?`, p.CurrentSessionID).
			Scan(&endsAt, &startedAt, &pausedAt, &sessStatus, &clientID, &clientName, &clientBalance, &clientBonus, &open)
		if err == nil && (sessStatus == SessionActive || sessStatus == SessionPaused) {
			status.ClientName = clientName
			status.ClientID = clientID
			status.ClientBalance = clientBalance
			status.ClientBonus = clientBonus
			status.SessionStartedAt = startedAt
			status.SessionOpen = open == 1
			status.SessionID = p.CurrentSessionID
			if sessStatus == SessionActive {
				status.RemainingSeconds = endsAt - nowUnix()
				status.EndsAt = endsAt
				if status.RemainingSeconds > 0 {
					status.Locked = false
				}
			} else {
				// Пауза — остаток заморожен, ПК заблокирован: бесплатно играть нельзя
				status.RemainingSeconds = endsAt - pausedAt
				status.EndsAt = 0
				status.Paused = true
			}
		}
	}

	if status.ClientID > 0 {
		if l, ok := clientLevel(db, status.ClientID); ok {
			status.ClientLevel = l.Name
		}
	}
	// свободный ПК, удерживаемый под бронь
	if status.Locked && !status.Paused {
		if b, ok := heldBooking(db, getSettings(), p.ID, nowUnix()); ok {
			name := b.Client
			if i := strings.IndexAny(name, " +0123456789"); i > 0 {
				name = name[:i]
			}
			status.Booking = &AgentBooking{StartAt: b.StartAt, EndAt: b.EndAt, Client: strings.TrimSpace(name), ClientID: b.ClientID}
		}
	}

	// heartbeat
	db.Exec("UPDATE pcs SET is_online = 1, last_seen = ? WHERE id = ?", nowUnix(), id)

	// ожидающие команды для этого ПК
	// (старше 2 минут не отдаём: вчерашнее «выключить» не должно сработать сегодня)
	cmdRows, err := db.Query("SELECT id, kind FROM pc_commands WHERE pc_id = ? AND status = 'queued' AND created_at > ? ORDER BY id", id, nowUnix()-120)
	if err == nil {
		for cmdRows.Next() {
			var c PendingCommand
			if cmdRows.Scan(&c.ID, &c.Kind) == nil {
				status.Commands = append(status.Commands, c)
			}
		}
		cmdRows.Close()
		// отдаём команду один раз, иначе перезагрузка без подтверждения зациклится
		for _, c := range status.Commands {
			db.Exec("UPDATE pc_commands SET status = 'sent' WHERE id = ?", c.ID)
		}
	}

	// сообщения от админа для этого ПК
	msgRows, err := db.Query("SELECT id, message FROM pc_messages WHERE pc_id = ? AND status = 'pending' AND created_at > ? ORDER BY id", id, nowUnix()-600)
	if err == nil {
		defer msgRows.Close()
		for msgRows.Next() {
			var m PendingMessage
			msgRows.Scan(&m.ID, &m.Message)
			status.Messages = append(status.Messages, m)
		}
	}

	// активные объявления (контент на экранах ПК)
	annRows, err := db.Query("SELECT id, title, text, active, created_at FROM announcements WHERE active = 1 ORDER BY id DESC LIMIT 5")
	if err == nil {
		defer annRows.Close()
		for annRows.Next() {
			var a Announcement
			var act int
			annRows.Scan(&a.ID, &a.Title, &a.Text, &act, &a.CreatedAt)
			a.Active = act == 1
			status.Announcements = append(status.Announcements, a)
		}
	}

	writeJSON(w, 200, status)
}

// --- Команды ПК (закрыть программы / выключить / перезагрузить) ---

func pcCommandHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Kind string `json:"kind"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !validCommand(req.Kind) {
		writeErr(w, 400, "Неизвестная команда")
		return
	}
	// «выход в Windows» (разблокировка киоска) и питание — только администратор;
	// закрыть игры перед новым гостем и вернуть киоск может и кассир
	if req.Kind != "close_apps" && req.Kind != "return_to_kiosk" {
		u := currentUser(r)
		if u == nil || roleLevel(u.Role) < roleLevel(RoleAdmin) {
			writeErr(w, 403, "Требуются права администратора")
			return
		}
	}
	var online int
	if err := db.QueryRow("SELECT is_online FROM pcs WHERE id = ?", id).Scan(&online); err != nil {
		writeErr(w, 404, "ПК не найден")
		return
	}
	if online == 0 {
		writeErr(w, 400, "ПК не на связи — команда не дойдёт")
		return
	}
	// «выход в Windows» — ставим сессию на паузу, чтобы время не шло
	if req.Kind == "exit_to_admin" {
		pauseSessionForPC(id)
	}
	_, err := insertID("INSERT INTO pc_commands (pc_id, kind, created_at) VALUES (?,?,?)", id, req.Kind, nowUnix())
	if err != nil {
		writeErr(w, 500, "Ошибка создания команды")
		return
	}
	logAction(r, "pc_command", "Команда «"+req.Kind+"» на ПК #"+itoa(id))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// pauseSessionForPC ставит активную сессию ПК на паузу (если идёт).
func pauseSessionForPC(pcID int64) {
	withTx(func(q Q) error {
		cur, err := activeSessionOnPC(q, pcID)
		if err != nil || cur == nil {
			return err
		}
		return pauseSession(q, cur.ID)
	})
}

func pcCommandAllHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind string `json:"kind"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !validCommand(req.Kind) {
		writeErr(w, 400, "Неизвестная команда")
		return
	}
	if req.Kind == "exit_to_admin" || req.Kind == "shutdown" || req.Kind == "reboot" || req.Kind == "close_apps" {
		u := currentUser(r)
		if u == nil || roleLevel(u.Role) < roleLevel(RoleAdmin) {
			writeErr(w, 403, "Требуются права администратора")
			return
		}
	}
	rows, err := db.Query("SELECT id FROM pcs WHERE is_online = 1")
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	var ids []int64
	for rows.Next() {
		var pcID int64
		rows.Scan(&pcID)
		ids = append(ids, pcID)
	}
	rows.Close()

	for _, pcID := range ids {
		if req.Kind == "exit_to_admin" {
			pauseSessionForPC(pcID)
		}
		insertID("INSERT INTO pc_commands (pc_id, kind, created_at) VALUES (?,?,?)", pcID, req.Kind, nowUnix())
	}
	logAction(r, "pc_command_all", "Команда «"+req.Kind+"» на все ПК ("+itoa(int64(len(ids)))+")")
	writeJSON(w, 200, map[string]interface{}{"count": len(ids)})
}

// pcMessageHandler — отправка сообщения на конкретный ПК.
func pcMessageHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Message string `json:"message"`
	}
	if err := jsonDecode(r, &req); err != nil || strings.TrimSpace(req.Message) == "" {
		writeErr(w, 400, "Введите сообщение")
		return
	}
	var exists int
	db.QueryRow("SELECT COUNT(*) FROM pcs WHERE id = ?", id).Scan(&exists)
	if exists == 0 {
		writeErr(w, 404, "ПК не найден")
		return
	}
	if _, err := insertID("INSERT INTO pc_messages (pc_id, message, created_at) VALUES (?,?,?)", id, req.Message, nowUnix()); err != nil {
		writeErr(w, 500, "Ошибка отправки")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// pcMessageAllHandler — отправка сообщения на все ПК.
func pcMessageAllHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Message string `json:"message"`
	}
	if err := jsonDecode(r, &req); err != nil || strings.TrimSpace(req.Message) == "" {
		writeErr(w, 400, "Введите сообщение")
		return
	}
	rows, err := db.Query("SELECT id FROM pcs")
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	var ids []int64
	for rows.Next() {
		var pcID int64
		rows.Scan(&pcID)
		ids = append(ids, pcID)
	}
	rows.Close()
	for _, pcID := range ids {
		insertID("INSERT INTO pc_messages (pc_id, message, created_at) VALUES (?,?,?)", pcID, req.Message, nowUnix())
	}
	writeJSON(w, 200, map[string]interface{}{"count": len(ids)})
}

// agentMessageAckHandler — агент подтверждает показ сообщения.
func agentMessageAckHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID int64 `json:"id"`
	}
	if err := jsonDecode(r, &req); err != nil || req.ID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	var pcID int64
	if err := db.QueryRow("SELECT pc_id FROM pc_messages WHERE id = ?", req.ID).Scan(&pcID); err != nil {
		writeErr(w, 404, "Сообщение не найдено")
		return
	}
	if !checkPCAgentAuth(r, pcID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	db.Exec("UPDATE pc_messages SET status = 'acked' WHERE id = ?", req.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func agentCommandAckHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := jsonDecode(r, &req); err != nil || req.ID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	var pcID int64
	if err := db.QueryRow("SELECT pc_id FROM pc_commands WHERE id = ?", req.ID).Scan(&pcID); err != nil {
		writeErr(w, 404, "Команда не найдена")
		return
	}
	if !checkPCAgentAuth(r, pcID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	status := req.Status
	if status != "done" && status != "error" {
		status = "done"
	}
	db.Exec("UPDATE pc_commands SET status = ?, done_at = ? WHERE id = ?", status, nowUnix(), req.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func validCommand(kind string) bool {
	return kind == "close_apps" || kind == "shutdown" || kind == "reboot" || kind == "exit_to_admin" || kind == "return_to_kiosk"
}

// agentHardwareHandler — приём данных о железе и дисках от агента.
func agentHardwareHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID    int64      `json:"pc_id"`
		CPU     string     `json:"cpu"`
		RAM     string     `json:"ram"`
		GPU     string     `json:"gpu"`
		Disks   []Disk     `json:"disks"`
		ShellOk *bool      `json:"shell_ok"`
		MAC     string     `json:"mac"`     // сетевая карта для Wake-on-LAN
		Windows *PCWindows `json:"windows"` // старый лаунчер не присылает
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	disksJSON, _ := json.Marshal(req.Disks)
	if req.ShellOk != nil {
		db.Exec("UPDATE pcs SET cpu = ?, ram = ?, gpu = ?, disks = ?, shell_ok = ?, last_seen = ? WHERE id = ?",
			req.CPU, req.RAM, req.GPU, string(disksJSON), boolToInt(*req.ShellOk), nowUnix(), req.PCID)
	} else {
		db.Exec("UPDATE pcs SET cpu = ?, ram = ?, gpu = ?, disks = ?, last_seen = ? WHERE id = ?",
			req.CPU, req.RAM, req.GPU, string(disksJSON), nowUnix(), req.PCID)
	}
	if req.Windows != nil {
		if b, err := json.Marshal(req.Windows); err == nil {
			db.Exec("UPDATE pcs SET win_state = ? WHERE id = ?", string(b), req.PCID)
		}
	}
	// MAC для включения по сети заполняется сам, если администратор не вписал его вручную
	if _, err := parseMAC(req.MAC); err == nil {
		db.Exec("UPDATE pcs SET mac = ? WHERE id = ? AND mac = ''", strings.ToUpper(req.MAC), req.PCID)
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// agentShellHandler — приём статуса оболочки: открыт ли рабочий стол (explorer запущен).
func agentShellHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID    int64 `json:"pc_id"`
		ShellOk *bool `json:"shell_ok"`
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 || req.ShellOk == nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	db.Exec("UPDATE pcs SET shell_ok = ?, last_seen = ? WHERE id = ?", boolToInt(*req.ShellOk), nowUnix(), req.PCID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// parseDisks разбирает JSON-строку дисков в []Disk.
func parseDisks(raw string) []Disk {
	if raw == "" {
		return []Disk{}
	}
	var disks []Disk
	if err := json.Unmarshal([]byte(raw), &disks); err != nil {
		return []Disk{}
	}
	return disks
}

// checkPCAgentAuth проверяет аутентификацию агента конкретного ПК.
// Приоритет — персональный токен ПК (X-PC-Token); затем глобальный AGENT_TOKEN (legacy).
func checkPCAgentAuth(r *http.Request, pcID int64) bool {
	provided := r.Header.Get("X-PC-Token")
	if provided == "" {
		provided = r.Header.Get("Authorization")
		provided = trimBearer(provided)
	}

	// 1) Персональный токен ПК
	if provided != "" {
		var tokenHash, macTokenHash string // из agent.json и выданный по MAC (общий образ)
		err := db.QueryRow("SELECT token_hash, mac_token_hash FROM pcs WHERE id = ?", pcID).Scan(&tokenHash, &macTokenHash)
		if h := hashToken(provided); err == nil && (h == tokenHash || h == macTokenHash) {
			return true
		}
		// 2) Глобальный токен (legacy)
		global := os.Getenv("AGENT_TOKEN")
		if global != "" && provided == global {
			return true
		}
		return false
	}

	// Токен не передан: разрешаем только если аутентификация вообще не настроена
	var tokenHash string
	err := db.QueryRow("SELECT token_hash FROM pcs WHERE id = ?", pcID).Scan(&tokenHash)
	if err != nil {
		return false
	}
	return tokenHash == "" && os.Getenv("AGENT_TOKEN") == ""
}

// knownAgent — запрос пришёл от любого зарегистрированного ПК клуба.
func knownAgent(r *http.Request) bool {
	token := r.Header.Get("X-PC-Token")
	if token == "" {
		return false
	}
	if g := os.Getenv("AGENT_TOKEN"); g != "" && token == g {
		return true
	}
	var n int
	h := hashToken(token)
	db.QueryRow("SELECT COUNT(*) FROM pcs WHERE token_hash = ? OR mac_token_hash = ?", h, h).Scan(&n)
	return n > 0
}

func trimBearer(s string) string {
	if strings.HasPrefix(s, "Bearer ") {
		return strings.TrimPrefix(s, "Bearer ")
	}
	return s
}

// --- Offline-детекция (в тикере) ---

func tickPCOffline() {
	threshold := nowUnix() - 60 // 60 сек без heartbeat
	db.Exec("UPDATE pcs SET is_online = 0 WHERE is_online = 1 AND last_seen < ? AND last_seen > 0", threshold)
}

// --- Таймер: завершение истёкших сессий ---

func tickSessions() {
	fixClockJump()
	now := nowUnix()
	rows, err := db.Query(`
		SELECT s.id, s.pc_id, COALESCE(p.name,'')
		FROM sessions s LEFT JOIN pcs p ON p.id = s.pc_id
		WHERE s.status = 'active' AND s.ends_at <= ?`, now)
	if err != nil {
		return
	}
	type exp struct {
		id, pcID int64
		pcName   string
	}
	var expired []exp
	for rows.Next() {
		var e exp
		rows.Scan(&e.id, &e.pcID, &e.pcName)
		expired = append(expired, e)
	}
	rows.Close()

	for _, e := range expired {
		var res finishResult
		err := withTx(func(q Q) (err error) {
			// пока мы читали список, сеанс могли продлить или завершить
			cur, err := loadSession(q, e.id)
			if err != nil || cur.Status != SessionActive || cur.EndsAt > nowUnix() {
				return errSkip
			}
			res, err = finishSession(q, e.id, 0)
			return err
		})
		if err == errSkip {
			continue
		}
		if err != nil {
			log.Printf("сеанс #%d не завершён: %v", e.id, err)
			continue
		}
		msg := "⛔ " + e.pcName + ": время сеанса истекло."
		if res.Due > 0 {
			msg += " К оплате: " + moneyStr(res.Due)
		}
		notifyTelegram(msg)
	}
}

var errSkip = errors.New("skip")
