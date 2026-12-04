package main

import (
	"net/http"
	"strconv"
)

const shiftSelect = `
	SELECT s.id, s.user_id, COALESCE(u.username,''), s.opened_at, s.closed_at,
	       s.opening_balance, s.closing_balance, s.total_sales, s.status, s.expected_cash
	FROM shifts s LEFT JOIN users u ON u.id = s.user_id `

func queryShifts(q Q, tail string, args ...any) ([]Shift, error) {
	rows, err := q.Query(shiftSelect+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Shift{}
	for rows.Next() {
		var s Shift
		if err := rows.Scan(&s.ID, &s.UserID, &s.UserName, &s.OpenedAt, &s.ClosedAt, &s.OpeningBalance, &s.ClosingBalance, &s.TotalSales, &s.Status, &s.ExpectedCash); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func shiftOpenHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OpeningBalance float64 `json:"opening_balance"`
	}
	if err := jsonDecode(r, &req); err != nil || req.OpeningBalance < 0 {
		writeErr(w, 400, "Укажите корректный остаток")
		return
	}
	userID := currentUserID(r)
	var id int64
	err := withTx(func(q Q) (err error) {
		if currentShift(q) > 0 {
			return fail(400, "Смена уже открыта")
		}
		id, err = q.Insert("INSERT INTO shifts (user_id, opened_at, opening_balance, status) VALUES (?,?,?,?)",
			userID, nowUnix(), req.OpeningBalance, ShiftOpen)
		if err != nil {
			return err
		}
		return record(q, txRecord{Kind: TxOpening, UserID: userID, Amount: req.OpeningBalance, Method: "cash", Note: "Открытие смены"})
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	notifyTelegram("🔓 Смена открыта. Начальный остаток: " + moneyStr(req.OpeningBalance))
	logAction(r, "shift_open", "Смена #"+itoa(id)+" открыта")
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

func shiftCloseHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClosingBalance float64 `json:"closing_balance"`
	}
	if err := jsonDecode(r, &req); err != nil || req.ClosingBalance < 0 {
		writeErr(w, 400, "Укажите корректный остаток")
		return
	}
	var t Totals
	var id int64
	var expected float64
	err := withTx(func(q Q) (err error) {
		if id = currentShift(q); id == 0 {
			return fail(400, "Нет открытой смены")
		}
		if t, err = shiftTotals(q, id); err != nil {
			return err
		}
		var opening float64
		if err = q.QueryRow("SELECT opening_balance FROM shifts WHERE id = ?", id).Scan(&opening); err != nil {
			return err
		}
		expected = round2(opening + t.Cash)
		if err = record(q, txRecord{Kind: TxClosing, UserID: currentUserID(r), Amount: req.ClosingBalance, Method: "cash", Note: "Закрытие смены"}); err != nil {
			return err
		}
		return run(q, "UPDATE shifts SET status = 'closed', closed_at = ?, closing_balance = ?, total_sales = ?, expected_cash = ? WHERE id = ?",
			nowUnix(), req.ClosingBalance, t.Sales, expected, id)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	diff := round2(req.ClosingBalance - expected)
	notifyTelegram("🔒 Смена закрыта. Выручка: " + moneyStr(t.Sales) + " (наличные " + moneyStr(t.Cash) + ", карта " + moneyStr(t.Card) +
		"). В кассе " + moneyStr(req.ClosingBalance) + ", расхождение " + moneyStr(diff))
	logAction(r, "shift_close", "Смена #"+itoa(id)+" закрыта · выручка "+moneyStr(t.Sales)+" · расхождение "+moneyStr(diff))
	writeJSON(w, 200, map[string]interface{}{"totals": t, "total_sales": t.Sales, "expected_cash": expected, "difference": diff})
}

func shiftCurrentHandler(w http.ResponseWriter, r *http.Request) {
	list, err := queryShifts(db, "WHERE s.status = 'open' ORDER BY s.id DESC LIMIT 1")
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	if len(list) == 0 {
		writeJSON(w, 200, map[string]interface{}{"shift": nil})
		return
	}
	s := list[0]
	t, err := shiftTotals(db, s.ID)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	s.TotalSales, s.ExpectedCash = t.Sales, round2(s.OpeningBalance+t.Cash)
	writeJSON(w, 200, map[string]interface{}{"shift": s, "totals": t})
}

func shiftsHistoryHandler(w http.ResponseWriter, r *http.Request) {
	list, err := queryShifts(db, "ORDER BY s.id DESC LIMIT 100")
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	for i := range list {
		if list[i].Status == ShiftOpen {
			if t, err := shiftTotals(db, list[i].ID); err == nil {
				list[i].TotalSales, list[i].ExpectedCash = t.Sales, round2(list[i].OpeningBalance+t.Cash)
			}
		}
	}
	writeJSON(w, 200, map[string]interface{}{"shifts": list})
}

func moneyStr(v float64) string {
	return strconv.FormatFloat(round2(v), 'f', 2, 64)
}
