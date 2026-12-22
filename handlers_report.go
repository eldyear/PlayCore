package main

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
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

// csvCol — колонка выгрузки: ключ (из запроса), заголовок, значение.
type csvCol[T any] struct {
	key, title string
	val        func(T) string
}

var txKindNames = map[string]string{
	TxTopup: "Пополнение времени", TxPackage: "Пакет", TxRefund: "Возврат", "client_deposit": "Пополнение клиента",
	"balance_pay": "Оплата с баланса", "bonus_pay": "Оплата бонусами", "booking_hold": "Предоплата брони с баланса",
	"booking_release": "Предоплата брони на баланс", TxPostpay: "Оплата открытого тарифа", TxWriteoff: "Долг списан",
	TxBonus: "Бонусы на баланс", TxOpening: "Открытие смены", TxClosing: "Закрытие смены", "sale": "Продажа товара",
}

var methodNames = map[string]string{"cash": "Наличные", "card": "Карта", "balance": "Баланс", "bonus": "Бонусы", "none": ""}

func csvStamp(u int64) string {
	if u <= 0 {
		return ""
	}
	return time.Unix(u, 0).Format("2006-01-02 15:04")
}

// csvDuration — «1:05» (часы:минуты), так Excel не путает с датой
func csvDuration(sec int64) string {
	return strconv.FormatInt(sec/3600, 10) + ":" + fmt.Sprintf("%02d", sec%3600/60)
}

func orName(m map[string]string, k string) string {
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

// txCSVCols — операции кассы и продажи товаров (продажа — Transaction с kind "sale").
var txCSVCols = []csvCol[Transaction]{
	{"time", "Время", func(t Transaction) string { return csvStamp(t.CreatedAt) }},
	{"kind", "Операция", func(t Transaction) string { return orName(txKindNames, t.Kind) }},
	{"pc", "ПК", func(t Transaction) string { return csvSafe(t.PCName) }},
	{"client", "Клиент", func(t Transaction) string { return csvSafe(t.ClientName) }},
	{"user", "Сотрудник", func(t Transaction) string { return csvSafe(t.UserName) }},
	{"shift", "Смена", func(t Transaction) string { return itoa(t.ShiftID) }},
	{"method", "Способ", func(t Transaction) string { return orName(methodNames, t.Method) }},
	{"amount", "Сумма", func(t Transaction) string {
		if t.Kind == TxRefund {
			return moneyStr(-t.Amount)
		}
		return moneyStr(t.Amount)
	}},
	{"minutes", "Минут", func(t Transaction) string {
		if t.Seconds <= 0 {
			return ""
		}
		return itoa(t.Seconds / 60)
	}},
	{"note", "Примечание", func(t Transaction) string { return csvSafe(t.Note) }},
}

// sessionCSVCols — завершённые сеансы: когда начались и закрылись, сколько играли.
var sessionCSVCols = []csvCol[Session]{
	{"started", "Начало", func(s Session) string { return csvStamp(s.StartedAt) }},
	{"ended", "Закрыт", func(s Session) string { return csvStamp(s.EndedAt) }},
	{"played", "Сыграно (ч:мм)", func(s Session) string { return csvDuration(s.FinalSeconds) }},
	{"pc", "ПК", func(s Session) string { return csvSafe(s.PCName) }},
	{"client", "Клиент", func(s Session) string {
		if s.ClientName == "" {
			return "Гость"
		}
		return csvSafe(s.ClientName)
	}},
	{"tariff", "Тариф", func(s Session) string { return csvSafe(s.TariffName) }},
	{"user", "Сотрудник", func(s Session) string { return csvSafe(s.UserName) }},
	{"paid_minutes", "Куплено минут", func(s Session) string {
		if s.Open {
			return ""
		}
		return itoa((s.TotalSeconds + s.PenaltySeconds) / 60)
	}},
	{"amount", "Стоимость", func(s Session) string { return moneyStr(s.FinalAmount) }},
	{"due", "Не оплачено", func(s Session) string { return moneyStr(s.DueAmount) }},
	{"paused", "Пауза (мин)", func(s Session) string { return itoa(s.PausedTotal / 60) }},
	{"penalty", "Штраф (мин)", func(s Session) string { return itoa(s.PenaltySeconds / 60) }},
	{"note", "Примечание", func(s Session) string { return csvSafe(s.Note) }},
}

// pickCols оставляет колонки из списка keys в их обычном порядке; пустой список — все.
func pickCols[T any](all []csvCol[T], keys string) []csvCol[T] {
	want := map[string]bool{}
	for _, k := range strings.Split(keys, ",") {
		if k = strings.TrimSpace(k); k != "" {
			want[k] = true
		}
	}
	if len(want) == 0 {
		return all
	}
	out := []csvCol[T]{}
	for _, c := range all {
		if want[c.key] {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

func writeCSV[T any](w http.ResponseWriter, name string, cols []csvCol[T], rows []T) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Write([]byte("\xEF\xBB\xBF")) // BOM — чтобы Excel открыл кириллицу
	c := csv.NewWriter(w)
	c.Comma = ';'
	head := make([]string, len(cols))
	for i, col := range cols {
		head[i] = col.title
	}
	c.Write(head)
	for _, row := range rows {
		line := make([]string, len(cols))
		for i, col := range cols {
			line[i] = col.val(row)
		}
		c.Write(line)
	}
	c.Flush()
}

// reportCSVHandler — выгрузка для Excel: what=sessions — сеансы, иначе операции и продажи.
// cols — ключи колонок через запятую (пусто — все).
func reportCSVHandler(w http.ResponseWriter, r *http.Request) {
	f := parseReportFilter(r)
	cols := r.URL.Query().Get("cols")
	if r.URL.Query().Get("what") == "sessions" {
		where, args := "WHERE s.status = 'ended'", []any{}
		for _, p := range []struct{ key, cond string }{{"from", "s.ended_at >= ?"}, {"to", "s.ended_at < ?"}, {"pc_id", "s.pc_id = ?"}, {"user_id", "s.user_id = ?"}} {
			if v := parseIntParam(r, p.key); v > 0 {
				where, args = where+" AND "+p.cond, append(args, v)
			}
		}
		list, err := querySessions(db, where+" ORDER BY s.ended_at", args...)
		if err != nil {
			writeAPIErr(w, err)
			return
		}
		writeCSV(w, "vexel-sessions.csv", pickCols(sessionCSVCols, cols), list)
		return
	}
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
	for _, s := range sales {
		txs = append(txs, Transaction{Kind: "sale", UserName: s.UserName, ShiftID: s.ShiftID, Method: s.Method,
			Amount: s.Amount, CreatedAt: s.CreatedAt, Note: s.ProductName + " ×" + itoa(s.Qty)})
	}
	sort.SliceStable(txs, func(i, j int) bool { return txs[i].CreatedAt < txs[j].CreatedAt })
	writeCSV(w, "vexel-report.csv", pickCols(txCSVCols, cols), txs)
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
