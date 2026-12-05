package main

import (
	"errors"
	"net/http"
	"strings"
)

// --- Вход клиента с лаунчера (привязка к сессии) ---

// agentClientLoginHandler — клиент вводит логин (телефон/имя) и пароль.
func agentClientLoginHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID     int64  `json:"pc_id"`
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 || strings.TrimSpace(req.Login) == "" {
		writeErr(w, 400, "Укажите ПК, логин и пароль")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	key := "client|" + itoa(req.PCID) + "|" + strings.ToLower(strings.TrimSpace(req.Login))
	if loginLimiter.blocked(key) {
		writeErr(w, 429, tooManyTries)
		return
	}
	c, found, err := findClient(db, req.Login, 0)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	if found && c.PasswordHash == "" {
		writeErr(w, 403, "У клиента не задан пароль. Обратитесь к администратору.")
		return
	}
	if !found || !checkPassword(c.PasswordHash, req.Password) {
		loginLimiter.fail(key)
		writeErr(w, 401, "Неверный логин или пароль")
		return
	}
	loginLimiter.reset(key)

	message := ""
	err = withTx(func(q Q) error {
		err := startSelfSession(q, req.PCID, c.ID)
		var ae apiError
		if errors.As(err, &ae) && ae.code == 402 {
			message = ae.msg // вход верный, но играть не на что
			return nil
		}
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_login", "Клиент «"+c.Name+"» вошёл на ПК #"+itoa(req.PCID))
	writeJSON(w, 200, map[string]interface{}{"client": c, "session_started": message == "", "message": message})
}

// startSelfSession — клиент сам садится за ПК: открытый сеанс, время ограничено балансом,
// деньги списываются по завершении за фактическое время.
func startSelfSession(q Q, pcID, clientID int64) error {
	cur, err := activeSessionOnPC(q, pcID)
	if err != nil {
		return err
	}
	if cur != nil {
		if cur.ClientID == clientID && cur.Status == SessionActive {
			return nil // уже играет здесь
		}
		return fail(409, "ПК занят другим сеансом")
	}
	if err := checkPCReady(q, pcID, false); err != nil {
		return err
	}
	if err := checkHold(q, pcID, clientID); err != nil {
		return err
	}
	var other string
	if q.QueryRow("SELECT p.name FROM sessions s JOIN pcs p ON p.id = s.pc_id WHERE s.client_id = ? AND s.status IN ('active','paused') LIMIT 1", clientID).Scan(&other) == nil {
		return fail(409, "Вы уже играете на «"+other+"»")
	}
	var due float64
	if err := q.QueryRow("SELECT COALESCE(SUM(due_amount),0) FROM sessions WHERE client_id = ?", clientID).Scan(&due); err != nil {
		return err
	}
	if due > 0 {
		return fail(402, "Есть неоплаченный долг "+moneyStr(due)+". Обратитесь к администратору.")
	}

	if err := arriveIfBooked(q, pcID, clientID); err != nil { // предоплата брони — на баланс
		return err
	}
	st := loadSettings(q)
	t := minuteTariff(q, st, pcID)
	factor, err := clientFactor(q, clientID)
	if err != nil {
		return err
	}
	bal, err := clientBalance(q, clientID)
	if err != nil {
		return err
	}
	rate := minuteRate(t, st) * factor
	if rate <= 0 {
		return fail(402, "Для вас не задана цена. Обратитесь к администратору.")
	}
	if bal < round2(rate*5) {
		return fail(402, "Недостаточно баланса: нужно минимум на 5 минут ("+moneyStr(rate*5)+"). Пополните у администратора.")
	}
	_, err = insertSession(q, startParams{PCID: pcID, ClientID: clientID, Note: "Вход клиента (оплата по завершении)"},
		t.ID, affordableSeconds(bal, rate, st), 0, rate, true, true)
	return err
}

// agentClientRegisterHandler — саморегистрация «стать клиентом».
func agentClientRegisterHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID     int64  `json:"pc_id"`
		Name     string `json:"name"`
		Phone    string `json:"phone"`
		Password string `json:"password"`
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	name := strings.TrimSpace(req.Name)
	phone := strings.TrimSpace(req.Phone)
	if name == "" {
		writeErr(w, 400, "Укажите имя")
		return
	}
	if req.Password == "" {
		writeErr(w, 400, "Укажите пароль")
		return
	}
	if len([]rune(name)) > 40 || len(phone) > 30 {
		writeErr(w, 400, "Слишком длинное имя или телефон")
		return
	}
	if err := checkClientForm(name, phone, 0, 0); err != nil {
		writeAPIErr(w, err)
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		writeErr(w, 500, "Ошибка хеширования")
		return
	}
	id, err := insertID(
		"INSERT INTO clients (name, phone, balance, bonus_points, discount_percent, notes, password_hash, created_at) VALUES (?,?,?,?,?,?,?,?)",
		name, phone, 0, 0, 0, "", hash, nowUnix(),
	)
	if err != nil {
		writeErr(w, 500, "Ошибка создания")
		return
	}
	// привязываем к предоплаченному гостевому сеансу; открытый гостевой остаётся за кассой
	db.Exec("UPDATE sessions SET client_id = ? WHERE pc_id = ? AND client_id = 0 AND open = 0 AND status IN ('active','paused')", id, req.PCID)
	logAction(r, "client_register", "Клиент «"+name+"» зарегистрировался с ПК #"+itoa(req.PCID))

	var c Client
	db.QueryRow("SELECT id, name, phone, balance, bonus_points, discount_percent, notes, password_hash, created_at FROM clients WHERE id = ?", id).
		Scan(&c.ID, &c.Name, &c.Phone, &c.Balance, &c.BonusPoints, &c.DiscountPercent, &c.Notes, &c.PasswordHash, &c.CreatedAt)
	writeJSON(w, 200, map[string]interface{}{"client": c})
}

// agentClientLogoutHandler — выход: останавливает сессию (с возвратом остатка) и отвязывает клиента.
func agentClientLogoutHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID int64 `json:"pc_id"`
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	var res finishResult
	stopped := false
	err := withTx(func(q Q) error {
		cur, err := activeSessionOnPC(q, req.PCID)
		if err != nil || cur == nil {
			return err
		}
		if cur.ClientID == 0 {
			return fail(400, "Гостевой сеанс завершает администратор")
		}
		stopped = true
		res, err = finishSession(q, cur.ID, 0)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_logout", "Клиент вышел с ПК #"+itoa(req.PCID))
	writeJSON(w, 200, map[string]interface{}{"ok": true, "charged": res.Amount, "refund": res.Refund, "due": res.Due, "stopped": stopped})
}

// --- Вызов администратора ---

// agentCallHandler — клиент нажимает кнопку вызова/заказа.
func agentCallHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID   int64  `json:"pc_id"`
		Reason string `json:"reason"`
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		req.Reason = "Вызов администратора"
	}
	var pcName, clientName string
	db.QueryRow("SELECT name FROM pcs WHERE id = ?", req.PCID).Scan(&pcName)
	db.QueryRow(`
		SELECT COALESCE(c.name,'')
		FROM pcs p
		LEFT JOIN sessions s ON s.id = p.current_session_id AND s.status IN ('active','paused')
		LEFT JOIN clients c ON c.id = s.client_id
		WHERE p.id = ?`, req.PCID).Scan(&clientName)

	id, err := insertID("INSERT INTO calls (pc_id, pc_name, client_name, reason, status, created_at) VALUES (?,?,?,?,?,?)",
		req.PCID, pcName, clientName, req.Reason, "open", nowUnix())
	if err != nil {
		writeErr(w, 500, "Ошибка создания")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

// callsListHandler — список открытых вызовов (для админки).
func callsListHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query("SELECT id, pc_id, pc_name, client_name, reason, status, created_at FROM calls WHERE status = 'open' ORDER BY id")
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	list := []Call{}
	for rows.Next() {
		var c Call
		rows.Scan(&c.ID, &c.PCID, &c.PCName, &c.ClientName, &c.Reason, &c.Status, &c.CreatedAt)
		list = append(list, c)
	}
	writeJSON(w, 200, map[string]interface{}{"calls": list})
}

// callResolveHandler — закрыть вызов (для админки).
func callResolveHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	db.Exec("UPDATE calls SET status = 'resolved' WHERE id = ?", id)
	logAction(r, "call_resolve", "Вызов #"+itoa(id)+" обработан")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Товары для лаунчера (меню «поесть/попить») ---

// agentProductsHandler — список активных товаров (auth по токену агента ПК).
func agentProductsHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	if !checkPCAgentAuth(r, id) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	rows, err := db.Query("SELECT id, name, category, price, stock, active FROM products WHERE active = 1 ORDER BY name")
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	list := []Product{}
	for rows.Next() {
		var p Product
		var active int
		rows.Scan(&p.ID, &p.Name, &p.Category, &p.Price, &p.Stock, &active)
		p.Active = active == 1
		list = append(list, p)
	}
	writeJSON(w, 200, map[string]interface{}{"products": list})
}

// agentBuyHandler — покупка товара клиентом с баланса (лаунчер).
func agentBuyHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID      int64  `json:"pc_id"`
		ProductID int64  `json:"product_id"`
		Qty       int64  `json:"qty"`
		Pay       string `json:"pay"` // balance (по умолчанию) | bonus
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 || req.ProductID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	if req.Qty <= 0 {
		req.Qty = 1
	}

	var p Product
	var amount, bal float64
	err := withTx(func(q Q) error {
		cur, err := activeSessionOnPC(q, req.PCID)
		if err != nil {
			return err
		}
		if cur == nil || cur.ClientID <= 0 {
			return fail(400, "Гость не может покупать с баланса — оплата через кассу")
		}
		method := "balance"
		if req.Pay == "bonus" {
			method = "bonus"
		}
		if p, amount, err = sellProduct(q, req.ProductID, req.Qty, 0, cur.ClientID, method); err != nil {
			return err
		}
		if method == "bonus" {
			err = spendBonus(q, cur.ClientID, amount)
		} else {
			err = spendBalance(q, cur.ClientID, amount)
		}
		if err != nil {
			return err
		}
		if bal, err = clientBalance(q, cur.ClientID); err != nil {
			return err
		}
		// товар нужно принести — сообщаем администратору
		_, err = q.Insert("INSERT INTO calls (pc_id, pc_name, client_name, reason, status, created_at) VALUES (?,?,?,?,?,?)",
			req.PCID, cur.PCName, cur.ClientName, map[string]string{"balance": "Оплачено с баланса: ", "bonus": "Оплачено бонусами: "}[method]+p.Name+" ×"+itoa(req.Qty), "open", nowUnix())
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "product_buy", "Покупка «"+p.Name+"» ×"+itoa(req.Qty)+" с баланса = "+moneyStr(amount))
	writeJSON(w, 200, map[string]interface{}{"amount": amount, "product": p.Name, "balance": bal})
}
