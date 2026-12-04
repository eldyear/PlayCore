package main

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"
)

// reportFilter — условия отчёта для transactions (t) и sales (s).
// Продажи товаров не привязаны к ПК: при фильтре по ПК они не учитываются.
type reportFilter struct {
	txWhere, salesWhere string
	txArgs, salesArgs   []any
}

func parseReportFilter(r *http.Request) reportFilter {
	f := reportFilter{txWhere: "1=1", salesWhere: "1=1"}
	add := func(cond string, v int64) {
		f.txWhere += " AND t." + cond
		f.txArgs = append(f.txArgs, v)
		f.salesWhere += " AND s." + cond
		f.salesArgs = append(f.salesArgs, v)
	}
	if v := parseIntParam(r, "from"); v > 0 {
		add("created_at >= ?", v)
	}
	if v := parseIntParam(r, "to"); v > 0 {
		add("created_at < ?", v)
	}
	if v := parseIntParam(r, "user_id"); v > 0 {
		add("user_id = ?", v)
	}
	if v := parseIntParam(r, "pc_id"); v > 0 {
		f.txWhere += " AND t.pc_id = ?"
		f.txArgs = append(f.txArgs, v)
		f.salesWhere, f.salesArgs = "", nil
	}
	return f
}

func queryTransactions(f reportFilter, limit int) ([]Transaction, error) {
	rows, err := db.Query(`
		SELECT t.id, t.kind, t.session_id, t.client_id, COALESCE(c.name,''), t.user_id, COALESCE(u.username,''),
		       t.shift_id, t.pc_id, COALESCE(p.name,''), t.amount, t.seconds, t.method, t.created_at, t.note
		FROM transactions t
		LEFT JOIN clients c ON c.id = t.client_id
		LEFT JOIN users u ON u.id = t.user_id
		LEFT JOIN pcs p ON p.id = t.pc_id
		WHERE `+f.txWhere+" ORDER BY t.id DESC LIMIT "+strconv.Itoa(limit), f.txArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Transaction{}
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.Kind, &t.SessionID, &t.ClientID, &t.ClientName, &t.UserID, &t.UserName,
			&t.ShiftID, &t.PCID, &t.PCName, &t.Amount, &t.Seconds, &t.Method, &t.CreatedAt, &t.Note); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func querySales(f reportFilter, limit int) ([]Sale, error) {
	list := []Sale{}
	if f.salesWhere == "" {
		return list, nil
	}
	rows, err := db.Query(`
		SELECT s.id, s.product_id, s.product_name, s.qty, s.unit_price, s.amount,
		       s.user_id, COALESCE(u.username,''), s.shift_id, s.method, s.created_at
		FROM sales s LEFT JOIN users u ON u.id = s.user_id
		WHERE `+f.salesWhere+" ORDER BY s.id DESC LIMIT "+strconv.Itoa(limit), f.salesArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s Sale
		if err := rows.Scan(&s.ID, &s.ProductID, &s.ProductName, &s.Qty, &s.UnitPrice, &s.Amount,
			&s.UserID, &s.UserName, &s.ShiftID, &s.Method, &s.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

// reportTransactionsHandler — итоги по всему периоду + последние операции.
func reportTransactionsHandler(w http.ResponseWriter, r *http.Request) {
	f := parseReportFilter(r)
	limit := 1000
	if n := parseIntParam(r, "limit"); n > 0 && n < 1000 {
		limit = int(n)
	}
	t, err := calcTotals(db, f.txWhere, f.txArgs, f.salesWhere, f.salesArgs)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	txs, err := queryTransactions(f, limit)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	sales, err := querySales(f, limit)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, 200, struct {
		Totals
		Transactions []Transaction `json:"transactions"`
		SalesList    []Sale        `json:"sales"`
	}{t, txs, sales})
}

// reportCSVHandler — выгрузка операций и продаж за период для Excel.
func reportCSVHandler(w http.ResponseWriter, r *http.Request) {
	f := parseReportFilter(r)
	const all = 1000000
	txs, err := queryTransactions(f, all)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	sales, err := querySales(f, all)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="vexel-report.csv"`)
	w.Write([]byte("\xEF\xBB\xBF")) // BOM — чтобы Excel открыл кириллицу
	c := csv.NewWriter(w)
	c.Comma = ';'
	stamp := func(u int64) string { return time.Unix(u, 0).Format("2006-01-02 15:04:05") }
	c.Write([]string{"Время", "Операция", "ПК", "Клиент", "Сотрудник", "Смена", "Способ", "Сумма", "Примечание"})
	for _, t := range txs {
		amount := t.Amount
		if t.Kind == TxRefund {
			amount = -amount
		}
		c.Write([]string{stamp(t.CreatedAt), t.Kind, csvSafe(t.PCName), csvSafe(t.ClientName), csvSafe(t.UserName), itoa(t.ShiftID), t.Method, moneyStr(amount), csvSafe(t.Note)})
	}
	for _, s := range sales {
		c.Write([]string{stamp(s.CreatedAt), "sale", "", "", csvSafe(s.UserName), itoa(s.ShiftID), s.Method, moneyStr(s.Amount), csvSafe(s.ProductName + " ×" + itoa(s.Qty))})
	}
	c.Flush()
}

// csvSafe не даёт Excel выполнить текст как формулу (имя клиента вводит сам клиент).
func csvSafe(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	return s
}

func parseIntParam(r *http.Request, key string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(key), 10, 64)
	return n
}
