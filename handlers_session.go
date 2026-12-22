package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// sessionStartHandler — запуск сеанса на одном ПК.
func sessionStartHandler(w http.ResponseWriter, r *http.Request) {
	var req startParams
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 {
		writeErr(w, 400, "Укажите ПК")
		return
	}
	req.userID = currentUserID(r)
	var s Session
	err := withTx(func(q Q) (err error) {
		s, err = startSession(q, req)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	detail := "Сеанс на «" + s.PCName + "» · "
	if s.Open {
		detail += "открытый тариф"
	} else {
		detail += itoa(s.TotalSeconds/60) + " мин · " + moneyStr(s.TotalAmount)
	}
	logAction(r, "session_start", detail)
	writeJSON(w, 200, map[string]interface{}{
		"session": s, "amount": s.TotalAmount, "seconds": s.TotalSeconds, "open": s.Open,
		"warning": bookingWarning(s),
	})
}

// bookingWarning — предупреждение, если сеанс заходит на чужую бронь.
func bookingWarning(s Session) string { return bookingWarningQ(db, s) }

func bookingWarningQ(q Q, s Session) string {
	end := s.EndsAt
	if s.Open {
		end = nowUnix() + 3*3600
	}
	var client string
	var start int64
	err := q.QueryRow("SELECT client, start_at FROM bookings WHERE pc_id = ? AND status = 'active' AND start_at < ? AND end_at > ? ORDER BY start_at LIMIT 1",
		s.PCID, end, nowUnix()).Scan(&client, &start)
	if err != nil {
		return ""
	}
	if mins := (start - nowUnix()) / 60; mins > 0 {
		return "Через " + itoa(mins) + " мин на этот ПК есть бронь: " + client
	}
	return "Сейчас на этот ПК есть бронь: " + client
}

// sessionQuoteHandler — расчёт цены до запуска или продления (ничего не записывает).
func sessionQuoteHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		startParams
		SessionID int64 `json:"session_id"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	st := getSettings()
	var t Tariff
	var err error
	if req.SessionID > 0 {
		var s Session
		if s, err = loadSession(db, req.SessionID); err == nil {
			req.ClientID = s.ClientID
			t, err = extendTariff(db, st, s, req.TariffID)
		}
	} else {
		if t, err = resolveTariff(db, st, req.TariffID, req.PCID); err == nil {
			t, err = sellNow(t, nowUnix(), 0)
		}
	}
	var disc discount
	if err == nil {
		disc, _, err = bestDiscount(db, req.ClientID, req.PromoCode)
	}
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	factor := disc.factor()
	if t.Kind == TariffOpen {
		writeJSON(w, 200, map[string]interface{}{"open": true, "per_hour": round2(minuteRate(t, st) * factor * 60), "discount": disc})
		return
	}
	seconds, amount, err := priceTime(t, st, factor, req.Minutes, req.Amount)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"open": false, "seconds": seconds, "amount": amount, "discount": disc})
}

// sessionBulkStartHandler — одинаковые условия на несколько ПК. Каждый ПК — отдельная
// операция: ошибка на одном не отменяет остальные.
func sessionBulkStartHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		startParams
		PCIDs []int64 `json:"pc_ids"`
	}
	if err := jsonDecode(r, &req); err != nil || len(req.PCIDs) == 0 {
		writeErr(w, 400, "Выберите хотя бы один ПК")
		return
	}
	started := []map[string]interface{}{}
	failed := []map[string]interface{}{}
	for _, pcID := range req.PCIDs {
		p := req.startParams
		p.PCID, p.userID = pcID, currentUserID(r)
		var s Session
		err := withTx(func(q Q) (err error) {
			s, err = startSession(q, p)
			return err
		})
		if err != nil {
			msg := "Внутренняя ошибка"
			var ae apiError
			if errors.As(err, &ae) {
				msg = ae.msg
			}
			failed = append(failed, map[string]interface{}{"pc_id": pcID, "error": msg})
			continue
		}
		started = append(started, map[string]interface{}{"pc_id": pcID, "session_id": s.ID, "seconds": s.TotalSeconds, "amount": s.TotalAmount})
	}
	if len(started) == 0 {
		writeErr(w, 400, failed[0]["error"].(string))
		return
	}
	logAction(r, "session_start", "Групповой запуск: "+itoa(int64(len(started)))+" ПК")
	writeJSON(w, 200, map[string]interface{}{"started": started, "failed": failed})
}

func sessionAddTimeHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req startParams
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	req.userID = currentUserID(r)
	var seconds int64
	var amount float64
	var s Session
	err := withTx(func(q Q) (err error) {
		if seconds, amount, err = extendSession(q, id, req); err != nil {
			return err
		}
		s, err = loadSession(q, id)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "session_extend", "«"+s.PCName+"» +"+itoa(seconds/60)+" мин · "+moneyStr(amount))
	writeJSON(w, 200, map[string]interface{}{"session": s, "amount": amount, "seconds": seconds})
}

// sessionPenaltyHandler — штраф: отнять время. Игрок видит сообщение с причиной.
func sessionPenaltyHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Minutes int64  `json:"minutes"`
		Reason  string `json:"reason"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	var seconds int64
	var amount float64
	var s Session
	err := withTx(func(q Q) (err error) {
		if seconds, amount, err = penaltySession(q, id, req.Minutes); err != nil {
			return err
		}
		if s, err = loadSession(q, id); err != nil {
			return err
		}
		msg := "Штраф: −" + itoa(seconds/60) + " мин"
		if req.Reason != "" {
			msg += ". " + req.Reason
		}
		_, err = q.Insert("INSERT INTO pc_messages (pc_id, message, created_at) VALUES (?,?,?)", s.PCID, msg, nowUnix())
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	text := "«" + s.PCName + "» −" + itoa(seconds/60) + " мин"
	if amount > 0 {
		text += " · +" + moneyStr(amount) + " к оплате"
	}
	if req.Reason != "" {
		text += " · " + req.Reason
	}
	logAction(r, "session_penalty", text)
	writeJSON(w, 200, map[string]interface{}{"session": s, "seconds": seconds, "amount": amount})
}

func sessionPauseHandler(w http.ResponseWriter, r *http.Request) {
	sessionToggle(w, r, "session_pause", "поставлен на паузу", func(q Q, s Session) error {
		if s.Status != SessionActive {
			return fail(400, "Сеанс нельзя поставить на паузу")
		}
		return pauseSession(q, s.ID)
	})
}

func sessionResumeHandler(w http.ResponseWriter, r *http.Request) {
	sessionToggle(w, r, "session_resume", "продолжен", func(q Q, s Session) error {
		return resumeSession(q, s.ID)
	})
}

func sessionToggle(w http.ResponseWriter, r *http.Request, action, verb string, fn func(Q, Session) error) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var s Session
	err := withTx(func(q Q) (err error) {
		if s, err = loadSession(q, id); err != nil {
			return err
		}
		if err = fn(q, s); err != nil {
			return err
		}
		s, err = loadSession(q, id)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, action, "Сеанс на «"+s.PCName+"» "+verb)
	writeJSON(w, 200, map[string]interface{}{"session": s})
}

func sessionStopHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var res finishResult
	var s Session
	err := withTx(func(q Q) (err error) {
		if res, err = finishSession(q, id, currentUserID(r)); err != nil {
			return err
		}
		s, err = loadSession(q, id)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "session_stop", "Сеанс на «"+s.PCName+"» завершён · "+itoa(res.Seconds/60)+" мин · "+moneyStr(res.Amount)+
		" · возврат "+moneyStr(res.Refund)+" · к оплате "+moneyStr(res.Due))
	writeJSON(w, 200, map[string]interface{}{
		"session": s, "final_amount": res.Amount, "final_seconds": res.Seconds, "total_amount": s.TotalAmount,
		"refund": res.Refund, "refund_to": res.RefundTo, "due": res.Due,
	})
}

// sessionPayHandler — оплата завершённого открытого сеанса. Списать долг может только админ.
func sessionPayHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Method string `json:"method"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if u := currentUser(r); req.Method == "writeoff" && (u == nil || roleLevel(u.Role) < roleLevel(RoleAdmin)) {
		writeErr(w, 403, "Списать долг может только администратор")
		return
	}
	var amount float64
	err := withTx(func(q Q) (err error) {
		amount, err = payDue(q, id, currentUserID(r), req.Method)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "session_pay", "Сеанс #"+itoa(id)+" · "+moneyStr(amount)+" · "+req.Method)
	writeJSON(w, 200, map[string]interface{}{"amount": amount})
}

func writeSessions(w http.ResponseWriter, tail string, args ...any) {
	list, err := querySessions(db, tail, args...)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"sessions": list})
}

func sessionsActiveHandler(w http.ResponseWriter, r *http.Request) {
	writeSessions(w, "WHERE s.status IN ('active','paused') ORDER BY s.id DESC")
}

// sessionsUnpaidHandler — завершённые сеансы с неоплаченным остатком.
func sessionsUnpaidHandler(w http.ResponseWriter, r *http.Request) {
	writeSessions(w, "WHERE s.status = 'ended' AND s.due_amount > 0 ORDER BY s.id DESC")
}

func sessionsHistoryHandler(w http.ResponseWriter, r *http.Request) {
	limit := int64(200)
	if n := parseIntParam(r, "limit"); n > 0 && n <= 1000 {
		limit = n
	}
	where, args := "WHERE s.status = 'ended'", []any{}
	if from := parseIntParam(r, "from"); from > 0 {
		where, args = where+" AND s.ended_at >= ?", append(args, from)
	}
	if to := parseIntParam(r, "to"); to > 0 {
		where, args = where+" AND s.ended_at < ?", append(args, to)
	}
	if pc := parseIntParam(r, "pc_id"); pc > 0 {
		where, args = where+" AND s.pc_id = ?", append(args, pc)
	}
	if u := parseIntParam(r, "user_id"); u > 0 {
		where, args = where+" AND s.user_id = ?", append(args, u)
	}
	writeSessions(w, where+" ORDER BY s.id DESC LIMIT "+strconv.FormatInt(limit, 10), args...)
}

// sessionMoveHandler — пересадка игрока на другой ПК.
func sessionMoveHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		PCID   int64 `json:"pc_id"`
		DryRun bool  `json:"dry_run"` // только посчитать, что будет (для подтверждения)
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 {
		writeErr(w, 400, "Укажите ПК")
		return
	}
	var res moveResult
	var s Session
	err := withTx(func(q Q) (err error) {
		if res, err = moveSession(q, id, req.PCID); err != nil {
			return err
		}
		if s, err = loadSession(q, id); err == nil && req.DryRun {
			return errSkip // откат: ничего не меняем
		}
		return err
	})
	if req.DryRun && err == errSkip {
		writeJSON(w, 200, map[string]interface{}{"dry_run": true, "open": s.Open, "from": res.From, "to": res.To,
			"old_left": res.OldLeft, "new_left": res.NewLeft, "old_rate": res.OldRate, "new_rate": res.NewRate, "warning": res.Warning})
		return
	}
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	detail := "Пересадка «" + res.From + "» → «" + res.To + "»"
	if s.Open {
		detail += " · " + moneyStr(res.OldRate) + "/ч → " + moneyStr(res.NewRate) + "/ч"
	} else {
		detail += " · осталось " + itoa(res.OldLeft/60) + " → " + itoa(res.NewLeft/60) + " мин"
	}
	logAction(r, "session_move", detail)
	writeJSON(w, 200, map[string]interface{}{"session": s, "from": res.From, "to": res.To,
		"old_left": res.OldLeft, "new_left": res.NewLeft, "old_rate": res.OldRate, "new_rate": res.NewRate, "warning": res.Warning})
}
