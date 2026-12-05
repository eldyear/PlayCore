package main

import (
	"net/http"
	"strconv"
)

// --- Список товаров ---

func productsListHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query("SELECT id, name, category, price, stock, active FROM products ORDER BY id")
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

func productCreateHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string  `json:"name"`
		Category string  `json:"category"`
		Price    float64 `json:"price"`
		Stock    int64   `json:"stock"`
		Active   *bool   `json:"active"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if req.Name == "" || req.Price < 0 || req.Stock < 0 {
		writeErr(w, 400, "Укажите название, цену и остаток не меньше нуля")
		return
	}
	active := true
	if req.Active != nil {
		active = *req.Active
	}
	id, err := insertID(
		"INSERT INTO products (name, category, price, stock, active) VALUES (?,?,?,?,?)",
		req.Name, req.Category, req.Price, req.Stock, boolToInt(active),
	)
	if err != nil {
		writeErr(w, 500, "Ошибка создания")
		return
	}
	logAction(r, "product_create", "Товар «"+req.Name+"» создан")
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

func productUpdateHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req Product
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if req.Name == "" || req.Price < 0 {
		writeErr(w, 400, "Укажите название и цену не меньше нуля")
		return
	}
	db.Exec(
		"UPDATE products SET name=?, category=?, price=?, active=? WHERE id=?",
		req.Name, req.Category, req.Price, boolToInt(req.Active), id,
	)
	logAction(r, "product_update", "Товар «"+req.Name+"» обновлён")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func productDeleteHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	db.Exec("DELETE FROM products WHERE id = ?", id)
	logAction(r, "product_delete", "Товар #"+itoa(id)+" удалён")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Продажа товара ---

func productSellHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Qty      int64  `json:"qty"`
		Method   string `json:"method"`
		ClientID int64  `json:"client_id"` // покупатель: кэшбэк или оплата бонусами
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if req.Qty <= 0 {
		req.Qty = 1
	}
	if req.Method == "" {
		req.Method = "cash"
	}
	if !validCashMethod(req.Method) && req.Method != "bonus" {
		writeErr(w, 400, "Товар продаётся за наличные, по карте или за бонусы")
		return
	}
	userID := currentUserID(r)
	var p Product
	var amount float64
	err := withTx(func(q Q) (err error) {
		if err = requireShift(q, loadSettings(q), req.Method); err != nil {
			return err
		}
		if p, amount, err = sellProduct(q, id, req.Qty, userID, req.ClientID, req.Method); err != nil {
			return err
		}
		if req.Method == "bonus" {
			return spendBonus(q, req.ClientID, amount)
		}
		return addBonus(q, loadSettings(q), req.ClientID, req.Method, amount)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "product_sell", "Продажа «"+p.Name+"» ×"+itoa(req.Qty)+" = "+moneyStr(amount))
	writeJSON(w, 200, map[string]interface{}{"amount": amount, "product": p.Name, "qty": req.Qty})
}

// sellProduct списывает товар со склада и пишет продажу в текущую смену.
func sellProduct(q Q, id, qty, userID, clientID int64, method string) (Product, float64, error) {
	var p Product
	var active int
	if err := q.QueryRow("SELECT id, name, price, stock, active FROM products WHERE id = ?", id).
		Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &active); err != nil || active == 0 {
		return p, 0, fail(404, "Товар не найден или снят с продажи")
	}
	if p.Stock < qty {
		return p, 0, fail(400, "Недостаточно на складе (осталось "+itoa(p.Stock)+")")
	}
	amount := round2(p.Price * float64(qty))
	if err := run(q, "UPDATE products SET stock = stock - ? WHERE id = ?", qty, id); err != nil {
		return p, 0, err
	}
	_, err := q.Insert(
		"INSERT INTO sales (product_id, product_name, qty, unit_price, amount, user_id, shift_id, method, created_at, client_id) VALUES (?,?,?,?,?,?,?,?,?,?)",
		id, p.Name, qty, p.Price, amount, userID, currentShift(q), method, nowUnix(), clientID)
	return p, amount, err
}

// --- Приход товара на склад ---

func productRestockHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Qty int64 `json:"qty"`
	}
	if err := jsonDecode(r, &req); err != nil || req.Qty <= 0 {
		writeErr(w, 400, "Укажите количество")
		return
	}
	db.Exec("UPDATE products SET stock = stock + ? WHERE id = ?", req.Qty, id)
	logAction(r, "product_restock", "Приход товара #"+itoa(id)+" +"+itoa(req.Qty))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// --- Список продаж ---

func salesListHandler(w http.ResponseWriter, r *http.Request) {
	list, err := querySales(reportFilter{salesWhere: "1=1"}, 500)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"sales": list})
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
