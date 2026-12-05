package main

import (
	"net/http"
	"strings"
)

func clientsListHandler(w http.ResponseWriter, r *http.Request) {
	levels, _ := loadLevels(db) // до основного запроса: у SQLite одно соединение
	rows, err := db.Query("SELECT c.id, c.name, c.phone, c.balance, c.bonus_points, c.discount_percent, c.notes, c.password_hash, c.created_at, " +
		strings.ReplaceAll(spentSQL, "?", "c.id") + " FROM clients c ORDER BY c.name")
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	list := []Client{}
	for rows.Next() {
		var c Client
		rows.Scan(&c.ID, &c.Name, &c.Phone, &c.Balance, &c.BonusPoints, &c.DiscountPercent, &c.Notes, &c.PasswordHash, &c.CreatedAt, &c.Spent)
		c.HasPassword = c.PasswordHash != ""
		c.Spent = round2(c.Spent)
		if l, ok := levelFor(levels, c.Spent); ok {
			c.Level = l.Name
		}
		list = append(list, c)
	}
	writeJSON(w, 200, map[string]interface{}{"clients": list})
}

func clientCreateHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string  `json:"name"`
		Phone           string  `json:"phone"`
		Balance         float64 `json:"balance"`
		BonusPoints     int64   `json:"bonus_points"`
		DiscountPercent float64 `json:"discount_percent"`
		Notes           string  `json:"notes"`
		Password        string  `json:"password"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if err := checkClientForm(req.Name, req.Phone, req.DiscountPercent, 0); err != nil {
		writeAPIErr(w, err)
		return
	}
	if req.Balance < 0 || req.BonusPoints < 0 {
		writeErr(w, 400, "Баланс и бонусы не могут быть отрицательными")
		return
	}
	pwdHash := ""
	if req.Password != "" {
		h, err := hashPassword(req.Password)
		if err != nil {
			writeErr(w, 500, "Ошибка хеширования")
			return
		}
		pwdHash = h
	}
	userID := currentUserID(r)
	var id int64
	err := withTx(func(q Q) (err error) {
		id, err = q.Insert(
			"INSERT INTO clients (name, phone, balance, bonus_points, discount_percent, notes, password_hash, created_at) VALUES (?,?,?,?,?,?,?,?)",
			req.Name, req.Phone, 0, req.BonusPoints, req.DiscountPercent, req.Notes, pwdHash, nowUnix())
		if err != nil || req.Balance == 0 {
			return err
		}
		// начальный баланс — это обычное пополнение через кассу
		return depositClient(q, id, userID, req.Balance, "cash", "Начальный баланс")
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_create", "Клиент «"+req.Name+"» создан")
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

func clientUpdateHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Name            string  `json:"name"`
		Phone           string  `json:"phone"`
		DiscountPercent float64 `json:"discount_percent"`
		Notes           string  `json:"notes"`
		Password        string  `json:"password"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if err := checkClientForm(req.Name, req.Phone, req.DiscountPercent, id); err != nil {
		writeAPIErr(w, err)
		return
	}
	db.Exec(
		"UPDATE clients SET name=?, phone=?, discount_percent=?, notes=? WHERE id=?",
		req.Name, req.Phone, req.DiscountPercent, req.Notes, id,
	)
	if req.Password != "" {
		h, _ := hashPassword(req.Password)
		db.Exec("UPDATE clients SET password_hash = ? WHERE id = ?", h, id)
	}
	logAction(r, "client_update", "Клиент «"+req.Name+"» обновлён")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func clientDeleteHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var name string
	var bal float64
	err := withTx(func(q Q) error {
		if err := q.QueryRow("SELECT name, balance FROM clients WHERE id = ?", id).Scan(&name, &bal); err != nil {
			return fail(404, "Клиент не найден")
		}
		var busy int
		if err := q.QueryRow("SELECT COUNT(*) FROM sessions WHERE client_id = ? AND (status IN ('active','paused') OR due_amount > 0)", id).Scan(&busy); err != nil {
			return err
		}
		if busy > 0 {
			return fail(400, "У клиента идёт сеанс или есть неоплаченный долг")
		}
		return run(q, "DELETE FROM clients WHERE id = ?", id)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_delete", "Клиент «"+name+"» удалён, баланс был "+moneyStr(bal))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// Пополнение баланса клиента (депозит)
func clientDepositHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Amount float64 `json:"amount"`
		Method string  `json:"method"`
		Note   string  `json:"note"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if req.Method == "" {
		req.Method = "cash"
	}
	userID := currentUserID(r)
	if err := withTx(func(q Q) error { return depositClient(q, id, userID, req.Amount, req.Method, req.Note) }); err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_deposit", "Пополнение клиента #"+itoa(id)+" +"+moneyStr(req.Amount))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// depositClient — пополнение баланса через кассу (с бонусами и продлением идущего сеанса).
func depositClient(q Q, id, userID int64, amount float64, method, note string) error {
	amount = round2(amount)
	if amount <= 0 {
		return fail(400, "Укажите сумму больше нуля")
	}
	if !validCashMethod(method) {
		return fail(400, "Пополнить баланс можно наличными или картой")
	}
	st := loadSettings(q)
	if err := requireShift(q, st, method); err != nil {
		return err
	}
	if err := changeBalance(q, id, amount); err != nil {
		return err
	}
	if err := record(q, txRecord{Kind: TxClientDeposit, ClientID: id, UserID: userID, Amount: amount, Method: method, Note: note}); err != nil {
		return err
	}
	if err := addBonus(q, st, id, method, amount); err != nil {
		return err
	}
	if err := firstDepositBonus(q, id, amount); err != nil {
		return err
	}
	return syncBalanceLimit(q, id)
}

// clientUseBonusHandler переводит бонусы на баланс: 1 балл = 1 единица валюты.
func clientUseBonusHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Points int64 `json:"points"`
	}
	if err := jsonDecode(r, &req); err != nil || req.Points <= 0 {
		writeErr(w, 400, "Укажите количество бонусов")
		return
	}
	userID := currentUserID(r)
	err := withTx(func(q Q) error {
		res, err := q.Exec("UPDATE clients SET bonus_points = bonus_points - ? WHERE id = ? AND bonus_points >= ?", req.Points, id, req.Points)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fail(400, "Недостаточно бонусов")
		}
		if err := changeBalance(q, id, float64(req.Points)); err != nil {
			return err
		}
		if err := record(q, txRecord{Kind: TxBonus, ClientID: id, UserID: userID, Amount: float64(req.Points), Method: "bonus", Note: "Бонусы переведены на баланс"}); err != nil {
			return err
		}
		return syncBalanceLimit(q, id)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_bonus", "Клиент #"+itoa(id)+": "+itoa(req.Points)+" бонусов на баланс")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Поиск клиента ---

func digits(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= '0' && c <= '9' {
			return c
		}
		return -1
	}, s)
}

// findClient ищет по телефону, затем по имени без учёта регистра (SQLite сам не умеет
// сравнивать кириллицу без регистра). exceptID — не учитывать этого клиента.
func findClient(q Q, login string, exceptID int64) (Client, bool, error) {
	login = strings.TrimSpace(login)
	rows, err := q.Query("SELECT id, name, phone, balance, bonus_points, discount_percent, notes, password_hash, created_at FROM clients WHERE id <> ? ORDER BY id", exceptID)
	if err != nil {
		return Client{}, false, err
	}
	defer rows.Close()
	var byName *Client
	phone := digits(login)
	for rows.Next() {
		var c Client
		if err := rows.Scan(&c.ID, &c.Name, &c.Phone, &c.Balance, &c.BonusPoints, &c.DiscountPercent, &c.Notes, &c.PasswordHash, &c.CreatedAt); err != nil {
			return Client{}, false, err
		}
		if len(phone) >= 5 && digits(c.Phone) == phone {
			return c, true, nil
		}
		if byName == nil && strings.EqualFold(strings.TrimSpace(c.Name), login) {
			byName = &c
		}
	}
	if byName != nil {
		return *byName, true, rows.Err()
	}
	return Client{}, false, rows.Err()
}

// checkClientForm: имя обязательно, скидка 0–100, имя и телефон не заняты.
func checkClientForm(name, phone string, discount float64, id int64) error {
	if strings.TrimSpace(name) == "" {
		return fail(400, "Укажите имя клиента")
	}
	if discount < 0 || discount > 100 {
		return fail(400, "Скидка должна быть от 0 до 100%")
	}
	for _, v := range []string{name, phone} {
		if strings.TrimSpace(v) == "" {
			continue
		}
		c, found, err := findClient(db, v, id)
		if err != nil {
			return err
		}
		if found {
			return fail(409, "Клиент с таким именем или телефоном уже есть: "+c.Name)
		}
	}
	return nil
}
