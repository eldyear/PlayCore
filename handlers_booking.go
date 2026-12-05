package main

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Брони.
//   - Бронь — на гостя (имя и телефон) или на клиента с аккаунтом.
//   - Предоплата — только клиенту: наличные или карта (это пополнение баланса, выручка) либо с баланса.
//     Деньги лежат на брони; при приходе или отмене возвращаются на баланс клиента.
//   - За N минут до начала ПК удерживается: в лаунчере «Забронировано на 18:00», чужой клиент не войдёт.
//   - Не пришёл за M минут после начала — бронь снимается сама; предоплата по настройке
//     возвращается на баланс или остаётся клубу.
//   - Клиент пришёл: кнопкой в админке или сам вошёл в лаунчере / его посадили — бронь исполнена.

const (
	BookingActive    = "active"
	BookingDone      = "done"
	BookingCancelled = "cancelled"
	BookingNoShow    = "noshow"

	TxBookingHold    = "booking_hold"    // предоплата с баланса на бронь (не выручка)
	TxBookingRelease = "booking_release" // предоплата вернулась на баланс (не выручка)

	// что делать с предоплатой при неявке
	NoShowKeep   = "keep"   // остаётся клубу
	NoShowRefund = "refund" // вся на баланс
	NoShowFee    = "fee"    // удержать плату за неявку, остальное на баланс
)

func migrateBookings() {
	ensureColumn("bookings", "client_id", "INTEGER NOT NULL DEFAULT 0")
	ensureColumn("bookings", "prepaid", "REAL NOT NULL DEFAULT 0")
	ensureColumn("bookings", "note", "TEXT NOT NULL DEFAULT ''")
	ensureColumn("bookings", "closed_at", "INTEGER NOT NULL DEFAULT 0")
}

const bookingCols = `b.id, b.pc_id, COALESCE(p.name,''), b.client, b.phone, b.start_at, b.end_at, b.kind, b.status, b.created_at,
	b.client_id, b.prepaid, b.note, b.closed_at`

func scanBooking(sc interface{ Scan(...any) error }) (Booking, error) {
	var b Booking
	err := sc.Scan(&b.ID, &b.PCID, &b.PCName, &b.Client, &b.Phone, &b.StartAt, &b.EndAt, &b.Kind, &b.Status, &b.CreatedAt,
		&b.ClientID, &b.Prepaid, &b.Note, &b.ClosedAt)
	return b, err
}

func loadBooking(q Q, id int64) (Booking, error) {
	b, err := scanBooking(q.QueryRow("SELECT "+bookingCols+" FROM bookings b LEFT JOIN pcs p ON p.id = b.pc_id WHERE b.id = ?", id))
	if err != nil {
		return b, fail(404, "Бронь не найдена")
	}
	return b, nil
}

// heldBooking — бронь, ради которой ПК сейчас удерживается (за hold минут до начала и до конца).
func heldBooking(q Q, st Settings, pcID, now int64) (Booking, bool) {
	b, err := scanBooking(q.QueryRow("SELECT "+bookingCols+` FROM bookings b LEFT JOIN pcs p ON p.id = b.pc_id
		WHERE b.pc_id = ? AND b.status = 'active' AND b.start_at - ? <= ? AND b.end_at > ? ORDER BY b.start_at LIMIT 1`,
		pcID, st.BookingHoldMinutes*60, now, now))
	return b, err == nil
}

func clockStr(unix int64) string { return time.Unix(unix, 0).Format("15:04") }

// releasePrepaid возвращает предоплату брони на баланс клиента.
func releasePrepaid(q Q, b Booking, userID int64, why string) error {
	return releasePart(q, b, b.Prepaid, userID, why)
}

// releasePart возвращает на баланс часть предоплаты; остальное остаётся клубу (уже в выручке).
func releasePart(q Q, b Booking, back float64, userID int64, why string) error {
	if b.Prepaid <= 0 || b.ClientID <= 0 {
		return nil
	}
	back = round2(math.Min(b.Prepaid, math.Max(0, back)))
	if err := run(q, "UPDATE bookings SET prepaid = 0 WHERE id = ?", b.ID); err != nil {
		return err
	}
	if back <= 0 {
		return nil
	}
	if err := changeBalance(q, b.ClientID, back); err != nil {
		return err
	}
	return record(q, txRecord{Kind: TxBookingRelease, ClientID: b.ClientID, UserID: userID, PC: b.PCID, Amount: back, Method: "balance",
		Note: "Предоплата брони #" + itoa(b.ID) + " на баланс: " + why})
}

// noShowRefund — сколько предоплаты вернуть на баланс при неявке.
func noShowRefund(st Settings, prepaid float64) float64 {
	switch st.BookingNoShowMode {
	case NoShowRefund:
		return prepaid
	case NoShowFee:
		return math.Max(0, prepaid-st.BookingNoShowFee)
	}
	return 0
}

func closeBooking(q Q, b Booking, status string) error {
	return run(q, "UPDATE bookings SET status = ?, closed_at = ? WHERE id = ? AND status = 'active'", status, nowUnix(), b.ID)
}

// arriveBooking — клиент пришёл: предоплата на баланс (ей и оплатит сеанс), бронь исполнена.
func arriveBooking(q Q, b Booking, userID int64) error {
	if b.Status != BookingActive {
		return fail(400, "Бронь уже закрыта")
	}
	if err := releasePrepaid(q, b, userID, "клиент пришёл"); err != nil {
		return err
	}
	if err := closeBooking(q, b, BookingDone); err != nil {
		return err
	}
	return syncClient(q, b.ClientID)
}

func syncClient(q Q, clientID int64) error {
	if clientID <= 0 {
		return nil
	}
	return syncBalanceLimit(q, clientID)
}

// auditSystem — запись в журнал от имени сервера (фоновые действия).
func auditSystem(action, detail string) {
	db.Exec("INSERT INTO audit_log (user_id, username, role, club_id, action, detail, created_at) VALUES (?,?,?,?,?,?,?)",
		0, "система", "", 0, action, detail, nowUnix())
}

// arriveIfBooked — при посадке клиента на удерживаемый за ним ПК бронь исполняется сама.
func arriveIfBooked(q Q, pcID, clientID int64) error {
	if clientID <= 0 {
		return nil
	}
	b, ok := heldBooking(q, loadSettings(q), pcID, nowUnix())
	if !ok || b.ClientID != clientID {
		return nil
	}
	return arriveBooking(q, b, 0)
}

// checkHold — ПК удерживается под чужую бронь: самому клиенту войти нельзя.
func checkHold(q Q, pcID, clientID int64) error {
	b, ok := heldBooking(q, loadSettings(q), pcID, nowUnix())
	if !ok || (b.ClientID > 0 && b.ClientID == clientID) {
		return nil
	}
	return fail(409, "ПК забронирован на "+clockStr(b.StartAt)+". Выберите другой компьютер или обратитесь к администратору.")
}

// takePrepay принимает предоплату за бронь.
func takePrepay(q Q, b Booking, amount float64, method string, userID int64) error {
	amount = round2(amount)
	if amount <= 0 {
		return nil
	}
	if b.ClientID <= 0 {
		return fail(400, "Предоплата — только для клиента с аккаунтом: деньги вернутся ему на баланс")
	}
	note := "Предоплата брони #" + itoa(b.ID) + " на " + clockStr(b.StartAt)
	switch method {
	case "cash", "card":
		st := loadSettings(q)
		if err := requireShift(q, st, method); err != nil {
			return err
		}
		if err := record(q, txRecord{Kind: TxClientDeposit, ClientID: b.ClientID, UserID: userID, PC: b.PCID, Amount: amount, Method: method, Note: note}); err != nil {
			return err
		}
		if err := addBonus(q, st, b.ClientID, method, amount); err != nil {
			return err
		}
	case "balance":
		if err := spendBalance(q, b.ClientID, amount); err != nil {
			return err
		}
		if err := record(q, txRecord{Kind: TxBookingHold, ClientID: b.ClientID, UserID: userID, PC: b.PCID, Amount: amount, Method: "balance", Note: note}); err != nil {
			return err
		}
	default:
		return fail(400, "Предоплата — наличными, картой или с баланса клиента")
	}
	return run(q, "UPDATE bookings SET prepaid = prepaid + ? WHERE id = ?", amount, b.ID)
}

// tickBookings снимает брони, на которые не пришли.
func tickBookings() {
	st := getSettings()
	if st.BookingNoShowMinutes <= 0 {
		return
	}
	rows, err := db.Query("SELECT b.id FROM bookings b WHERE b.status = 'active' AND b.start_at + ? <= ?", st.BookingNoShowMinutes*60, nowUnix())
	if err != nil {
		return
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		var b Booking
		err := withTx(func(q Q) error {
			var err error
			if b, err = loadBooking(q, id); err != nil {
				return err
			}
			// клиент уже играет на этом ПК — значит пришёл
			if s, _ := activeSessionOnPC(q, b.PCID); s != nil && b.ClientID > 0 && s.ClientID == b.ClientID {
				return closeBooking(q, b, BookingDone)
			}
			why := "не пришёл"
			if st.BookingNoShowMode == NoShowFee {
				why += ", удержана плата за неявку " + moneyStr(math.Min(b.Prepaid, st.BookingNoShowFee))
			}
			if err := releasePart(q, b, noShowRefund(st, b.Prepaid), 0, why); err != nil {
				return err
			}
			if err := closeBooking(q, b, BookingNoShow); err != nil {
				return err
			}
			return syncClient(q, b.ClientID)
		})
		if err == nil && b.Status == BookingActive {
			auditSystem("booking_noshow", "Бронь «"+b.Client+"» на "+b.PCName+" в "+clockStr(b.StartAt)+" снята: не пришёл")
		}
	}
}

// --- API ---

func bookingsListHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	where := "1=1"
	args := []interface{}{}
	if from > 0 {
		where += " AND b.end_at > ?"
		args = append(args, from)
	}
	if to > 0 {
		where += " AND b.start_at < ?"
		args = append(args, to)
	}
	rows, err := db.Query("SELECT "+bookingCols+", COALESCE(c.name,'') FROM bookings b LEFT JOIN pcs p ON p.id = b.pc_id LEFT JOIN clients c ON c.id = b.client_id WHERE "+where+" ORDER BY b.start_at ASC", args...)
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	list := []Booking{}
	for rows.Next() {
		var b Booking
		var account string
		if rows.Scan(&b.ID, &b.PCID, &b.PCName, &b.Client, &b.Phone, &b.StartAt, &b.EndAt, &b.Kind, &b.Status, &b.CreatedAt,
			&b.ClientID, &b.Prepaid, &b.Note, &b.ClosedAt, &account) == nil {
			if b.Client == "" {
				b.Client = account
			}
			list = append(list, b)
		}
	}
	writeJSON(w, 200, map[string]interface{}{"bookings": list})
}

type bookingReq struct {
	PCID         int64   `json:"pc_id"`
	ClientID     int64   `json:"client_id"`
	Client       string  `json:"client"`
	Phone        string  `json:"phone"`
	StartAt      int64   `json:"start_at"`
	EndAt        int64   `json:"end_at"`
	Kind         string  `json:"kind"`
	Note         string  `json:"note"`
	Prepay       float64 `json:"prepay"`
	PrepayMethod string  `json:"prepay_method"`
}

// check проверяет бронь и подставляет имя и телефон клиента с аккаунтом.
func (b *bookingReq) check(q Q, id int64) error {
	b.Client, b.Phone = strings.TrimSpace(b.Client), strings.TrimSpace(b.Phone)
	if b.PCID <= 0 || b.StartAt <= 0 || b.EndAt <= b.StartAt {
		return fail(400, "Укажите ПК и корректное время")
	}
	if b.ClientID > 0 {
		var name, phone string
		if q.QueryRow("SELECT name, phone FROM clients WHERE id = ?", b.ClientID).Scan(&name, &phone) != nil {
			return fail(404, "Клиент не найден")
		}
		if b.Client == "" {
			b.Client = name
		}
		if b.Phone == "" {
			b.Phone = phone
		}
	}
	if b.Client == "" && b.Phone == "" {
		return fail(400, "Укажите клиента, имя или телефон")
	}
	if b.Kind == "" {
		b.Kind = "blue"
	}
	var maintenance int
	if q.QueryRow("SELECT maintenance FROM pcs WHERE id = ?", b.PCID).Scan(&maintenance) != nil {
		return fail(404, "ПК не найден")
	}
	if maintenance == 1 {
		return fail(400, "ПК в обслуживании — бронь создать нельзя")
	}
	return checkBooking(q, id, b.PCID, b.StartAt, b.EndAt)
}

func bookingCreateHandler(w http.ResponseWriter, r *http.Request) {
	var req bookingReq
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	userID := currentUserID(r)
	var id int64
	err := withTx(func(q Q) error {
		if err := req.check(q, 0); err != nil {
			return err
		}
		var err error
		id, err = q.Insert("INSERT INTO bookings (pc_id, client, phone, start_at, end_at, kind, status, created_at, client_id, note) VALUES (?,?,?,?,?,?,?,?,?,?)",
			req.PCID, req.Client, req.Phone, req.StartAt, req.EndAt, req.Kind, BookingActive, nowUnix(), req.ClientID, req.Note)
		if err != nil {
			return err
		}
		b, err := loadBooking(q, id)
		if err != nil {
			return err
		}
		return takePrepay(q, b, req.Prepay, req.PrepayMethod, userID)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	detail := "Бронь «" + req.Client + "» на ПК #" + itoa(req.PCID) + " в " + clockStr(req.StartAt)
	if req.Prepay > 0 {
		detail += " · предоплата " + moneyStr(req.Prepay)
	}
	logAction(r, "booking_create", detail)
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

// bookingUpdateHandler меняет время, ПК и данные брони; деньги и статус меняются отдельными действиями.
func bookingUpdateHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req bookingReq
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	userID := currentUserID(r)
	err := withTx(func(q Q) error {
		b, err := loadBooking(q, id)
		if err != nil {
			return err
		}
		if b.Status != BookingActive {
			return fail(400, "Бронь уже закрыта")
		}
		if req.ClientID == 0 {
			req.ClientID = b.ClientID
		}
		if b.Prepaid > 0 && req.ClientID != b.ClientID {
			return fail(400, "По брони внесена предоплата — клиента сменить нельзя. Отмените бронь и создайте новую.")
		}
		if err := req.check(q, id); err != nil {
			return err
		}
		if err := run(q, "UPDATE bookings SET pc_id=?, client=?, phone=?, start_at=?, end_at=?, kind=?, client_id=?, note=? WHERE id=?",
			req.PCID, req.Client, req.Phone, req.StartAt, req.EndAt, req.Kind, req.ClientID, req.Note, id); err != nil {
			return err
		}
		b.ClientID, b.PCID, b.StartAt = req.ClientID, req.PCID, req.StartAt
		return takePrepay(q, b, req.Prepay, req.PrepayMethod, userID)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// bookingActionHandler — «Клиент пришёл» и «Отменить» (предоплата — на баланс клиента).
func bookingActionHandler(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := parseID(r)
		if !ok {
			writeErr(w, 400, "Некорректный id")
			return
		}
		userID := currentUserID(r)
		var b Booking
		err := withTx(func(q Q) error {
			var err error
			if b, err = loadBooking(q, id); err != nil {
				return err
			}
			if action == "arrive" {
				return arriveBooking(q, b, userID)
			}
			if b.Status != BookingActive {
				return fail(400, "Бронь уже закрыта")
			}
			if err := releasePrepaid(q, b, userID, "бронь отменена"); err != nil {
				return err
			}
			if err := closeBooking(q, b, BookingCancelled); err != nil {
				return err
			}
			return syncClient(q, b.ClientID)
		})
		if err != nil {
			writeAPIErr(w, err)
			return
		}
		what := map[string]string{"arrive": "Клиент пришёл", "cancel": "Бронь отменена"}[action]
		logAction(r, "booking_"+action, what+": «"+b.Client+"» на "+b.PCName)
		writeJSON(w, 200, map[string]interface{}{"ok": true, "prepaid": b.Prepaid, "client_id": b.ClientID, "pc_id": b.PCID,
			"minutes": (b.EndAt - b.StartAt) / 60})
	}
}

// bookingDeleteHandler удаляет бронь; внесённая предоплата сначала возвращается на баланс.
func bookingDeleteHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	userID := currentUserID(r)
	err := withTx(func(q Q) error {
		b, err := loadBooking(q, id)
		if err != nil {
			return err
		}
		if err := releasePrepaid(q, b, userID, "бронь удалена"); err != nil {
			return err
		}
		if err := run(q, "DELETE FROM bookings WHERE id = ?", id); err != nil {
			return err
		}
		return syncClient(q, b.ClientID)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "booking_delete", "Бронь #"+itoa(id)+" удалена")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// checkBooking — на одном ПК брони не должны пересекаться.
func checkBooking(q Q, id, pcID, start, end int64) error {
	var client string
	err := q.QueryRow("SELECT client FROM bookings WHERE pc_id = ? AND id <> ? AND status = 'active' AND start_at < ? AND end_at > ? LIMIT 1", pcID, id, end, start).Scan(&client)
	if err == nil {
		return fail(409, "Это время уже занято бронью: "+client)
	}
	return nil
}
