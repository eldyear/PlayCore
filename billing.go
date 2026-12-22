package main

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"
)

// Расчёты клуба. Правила:
//   - выручка = реально полученные деньги (наличные + карта) минус возвраты;
//     траты с баланса выручкой не считаются — деньги учтены при пополнении;
//   - операция относится к смене, открытой в момент операции;
//   - ставка открытого сеанса фиксируется при старте;
//   - остаток предоплаты клиенту возвращается на баланс, гостю — через кассу;
//   - то, что не покрыл баланс, остаётся долгом сеанса (due_amount).

const maxSessionSeconds = int64(7 * 24 * 3600)

func validCashMethod(m string) bool { return m == "cash" || m == "card" }
func validMethod(m string) bool     { return validCashMethod(m) || m == "balance" || m == "bonus" }

func currentShift(q Q) int64 {
	var id int64
	q.QueryRow("SELECT id FROM shifts WHERE status = 'open' ORDER BY id DESC LIMIT 1").Scan(&id)
	return id
}

// requireShift — деньги через кассу принимаем только при открытой смене.
func requireShift(q Q, st Settings, method string) error {
	if st.RequireShift && validCashMethod(method) && currentShift(q) == 0 {
		return fail(400, "Откройте смену, чтобы проводить продажи")
	}
	return nil
}

type txRecord struct {
	Kind                            string
	SessionID, ClientID, UserID, PC int64
	Amount                          float64
	Seconds                         int64
	Method, Note                    string
}

// record пишет операцию в журнал кассы, всегда в текущую смену.
func record(q Q, t txRecord) error {
	_, err := q.Insert(
		"INSERT INTO transactions (kind, session_id, client_id, user_id, shift_id, pc_id, amount, seconds, method, created_at, note) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
		t.Kind, t.SessionID, t.ClientID, t.UserID, currentShift(q), t.PC, t.Amount, t.Seconds, t.Method, nowUnix(), t.Note)
	return err
}

// --- Тарифы и цены ---

func loadTariff(q Q, id int64) (Tariff, bool) {
	var t Tariff
	var active, until int
	err := q.QueryRow("SELECT id, name, kind, price_per_minute, price_per_hour, duration_minutes, package_price, active, sell_from, sell_to, sell_until FROM tariffs WHERE id = ?", id).
		Scan(&t.ID, &t.Name, &t.Kind, &t.PricePerMinute, &t.PricePerHour, &t.DurationMinutes, &t.PackagePrice, &active, &t.SellFrom, &t.SellTo, &until)
	t.Active, t.SellUntil = active == 1, until == 1
	return t, err == nil && t.Active
}

// resolveTariff: явный тариф → тариф ПК → цена зоны → цена по умолчанию.
// Цена тарифа берётся для зоны ПК, если для неё задана своя.
func resolveTariff(q Q, st Settings, tariffID, pcID int64) (Tariff, error) {
	zone := pcZoneID(q, pcID)
	if tariffID > 0 {
		t, ok := loadTariff(q, tariffID)
		if !ok {
			return t, fail(400, "Тариф не найден или отключён")
		}
		return withZonePrice(q, t, zone), nil
	}
	var pid int64
	q.QueryRow("SELECT tariff_id FROM pcs WHERE id = ?", pcID).Scan(&pid)
	if pid > 0 {
		if t, ok := loadTariff(q, pid); ok {
			return withZonePrice(q, t, zone), nil
		}
	}
	if t, ok := zoneTariff(q, zone); ok {
		return t, nil
	}
	return defaultTariff(st), nil
}

// sellNow проверяет часы продажи пакета. from — когда начнётся купленное время (при продлении — конец
// нынешнего). Если пакет заканчивается вместе с часами продажи, лишнее время отрезается.
func sellNow(t Tariff, now, from int64) (Tariff, error) {
	if t.Kind != TariffPackage || t.SellFrom == t.SellTo {
		return t, nil
	}
	at := time.Unix(now, 0)
	if !inMinutes(t.SellFrom, t.SellTo, int64(at.Hour()*60+at.Minute())) {
		return t, fail(400, "Пакет «"+t.Name+"» продаётся с "+hhmm(t.SellFrom)+" до "+hhmm(t.SellTo))
	}
	if !t.SellUntil {
		return t, nil
	}
	end := time.Date(at.Year(), at.Month(), at.Day(), int(t.SellTo/60), int(t.SellTo%60), 0, 0, at.Location())
	if end.Unix() <= now {
		end = time.Date(at.Year(), at.Month(), at.Day()+1, int(t.SellTo/60), int(t.SellTo%60), 0, 0, at.Location())
	}
	left := (end.Unix() - max(now, from) + 59) / 60
	if left <= 0 {
		return t, fail(400, "Пакет «"+t.Name+"» действует только до "+hhmm(t.SellTo))
	}
	t.DurationMinutes = min(t.DurationMinutes, left)
	return t, nil
}

// inMinutes — минута суток внутри промежутка, в том числе через полночь (22:00–02:00).
func inMinutes(from, to, m int64) bool {
	if from <= to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

func hhmm(m int64) string { return fmt.Sprintf("%02d:%02d", m/60%24, m%60) }

func defaultTariff(st Settings) Tariff {
	return Tariff{Name: "Стандарт", Kind: TariffHourly, PricePerMinute: st.DefaultPricePerMin, Active: true}
}

// minuteTariff — поминутный тариф ПК: для самостоятельного входа и продления.
// Пакет за минуту не продаётся, вместо него берётся цена по умолчанию.
func minuteTariff(q Q, st Settings, pcID int64) Tariff {
	t, err := resolveTariff(q, st, 0, pcID)
	if err != nil || t.Kind == TariffPackage {
		return defaultTariff(st)
	}
	return t
}

// minuteRate — цена минуты по почасовому/открытому тарифу.
func minuteRate(t Tariff, st Settings) float64 {
	if t.PricePerHour > 0 {
		return t.PricePerHour / 60
	}
	if t.PricePerMinute > 0 {
		return t.PricePerMinute
	}
	return st.DefaultPricePerMin
}

// clientFactor — множитель цены: самая большая из скидок клиента и действующих акций (см. loyalty.go).
func clientFactor(q Q, clientID int64) (float64, error) {
	d, _, err := bestDiscount(q, clientID, "")
	return d.factor(), err
}

// priceTime возвращает секунды и сумму к оплате. Время и деньги всегда соответствуют друг другу.
func priceTime(t Tariff, st Settings, factor float64, minutes int64, amount float64) (int64, float64, error) {
	if t.Kind == TariffPackage {
		if t.DurationMinutes <= 0 {
			return 0, 0, fail(400, "У пакета не задана длительность")
		}
		return t.DurationMinutes * 60, round2(t.PackagePrice * factor), nil
	}
	rate := minuteRate(t, st) * factor
	switch {
	case minutes > 0:
		if minutes*60 > maxSessionSeconds {
			return 0, 0, fail(400, "Слишком большое время сеанса")
		}
		return minutes * 60, round2(rate * float64(minutes)), nil
	case amount > 0 && rate > 0:
		sec := amount / rate * 60
		if sec > float64(maxSessionSeconds) {
			return 0, 0, fail(400, "Слишком большая сумма")
		}
		return int64(sec), round2(amount), nil
	}
	return 0, 0, fail(400, "Укажите минуты или сумму")
}

func checkMaxMinutes(st Settings, seconds int64) error {
	if st.MaxMinutes > 0 && seconds > st.MaxMinutes*60 {
		return fail(400, "Превышен лимит сеанса: не больше "+itoa(st.MaxMinutes)+" мин")
	}
	return nil
}

// --- Баланс и бонусы ---

func clientBalance(q Q, clientID int64) (float64, error) {
	var b float64
	if err := q.QueryRow("SELECT balance FROM clients WHERE id = ?", clientID).Scan(&b); err != nil {
		return 0, fail(404, "Клиент не найден")
	}
	return round2(b), nil
}

func changeBalance(q Q, clientID int64, delta float64) error {
	b, err := clientBalance(q, clientID)
	if err != nil {
		return err
	}
	return run(q, "UPDATE clients SET balance = ? WHERE id = ?", round2(b+delta), clientID)
}

// spendBalance списывает деньги, не трогая то, что уже «наиграно» в открытых сеансах.
func spendBalance(q Q, clientID int64, amount float64) error {
	if clientID <= 0 {
		return fail(400, "Оплата с баланса требует клиента")
	}
	b, err := clientBalance(q, clientID)
	if err != nil {
		return err
	}
	open, err := openSessionsOf(q, clientID)
	if err != nil {
		return err
	}
	free := b
	for _, s := range open {
		free -= openCharge(s, activeSeconds(s, nowUnix()))
	}
	if round2(free) < amount {
		return fail(400, "Недостаточно средств на балансе (нужно "+moneyStr(amount)+", доступно "+moneyStr(math.Max(0, free))+")")
	}
	if err := changeBalance(q, clientID, -amount); err != nil {
		return err
	}
	return syncBalanceLimit(q, clientID)
}

// addBonus начисляет кэшбэк за деньги, внесённые клиентом через кассу (наличные или карта).
func addBonus(q Q, st Settings, clientID int64, method string, amount float64) error {
	if clientID <= 0 || !validCashMethod(method) {
		return nil
	}
	return addPoints(q, clientID, int64(amount*bonusRate(q, st, clientID)))
}

// --- Сеансы ---

const sessionSelect = `
	SELECT s.id, s.pc_id, COALESCE(p.name,''), s.client_id, COALESCE(c.name,''),
	       s.tariff_id, COALESCE(t.name,''), s.user_id, COALESCE(u.username,''),
	       s.shift_id, s.started_at, s.ends_at, s.paused_at, s.status,
	       s.total_seconds, s.total_amount, s.ended_at, s.note,
	       s.paused_total, s.final_seconds, s.final_amount, s.open, s.rate, s.due_amount, s.balance_limited,
	       s.base_seconds, s.base_amount, s.penalty_seconds
	FROM sessions s
	LEFT JOIN pcs p ON p.id = s.pc_id
	LEFT JOIN clients c ON c.id = s.client_id
	LEFT JOIN tariffs t ON t.id = s.tariff_id
	LEFT JOIN users u ON u.id = s.user_id `

func querySessions(q Q, tail string, args ...any) ([]Session, error) {
	rows, err := q.Query(sessionSelect+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := nowUnix()
	list := []Session{}
	for rows.Next() {
		var s Session
		var open, limited int
		if err := rows.Scan(&s.ID, &s.PCID, &s.PCName, &s.ClientID, &s.ClientName,
			&s.TariffID, &s.TariffName, &s.UserID, &s.UserName,
			&s.ShiftID, &s.StartedAt, &s.EndsAt, &s.PausedAt, &s.Status,
			&s.TotalSeconds, &s.TotalAmount, &s.EndedAt, &s.Note,
			&s.PausedTotal, &s.FinalSeconds, &s.FinalAmount, &open, &s.Rate, &s.DueAmount, &limited,
			&s.BaseSeconds, &s.BaseAmount, &s.PenaltySeconds); err != nil {
			return nil, err
		}
		s.Open, s.BalanceLimited = open == 1, limited == 1
		switch s.Status {
		case SessionActive:
			s.RemainingSeconds = max(0, s.EndsAt-now)
		case SessionPaused:
			s.RemainingSeconds = max(0, s.EndsAt-s.PausedAt)
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func loadSession(q Q, id int64) (Session, error) {
	list, err := querySessions(q, "WHERE s.id = ?", id)
	if err != nil {
		return Session{}, err
	}
	if len(list) == 0 {
		return Session{}, fail(404, "Сеанс не найден")
	}
	return list[0], nil
}

// activeSessionOnPC возвращает идущий сеанс ПК (или nil).
func activeSessionOnPC(q Q, pcID int64) (*Session, error) {
	list, err := querySessions(q, "WHERE s.pc_id = ? AND s.status IN ('active','paused') ORDER BY s.id DESC LIMIT 1", pcID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func openSessionsOf(q Q, clientID int64) ([]Session, error) {
	return querySessions(q, "WHERE s.client_id = ? AND s.open = 1 AND s.status IN ('active','paused')", clientID)
}

// activeSeconds — сыгранное время без пауз, не больше купленного/разрешённого.
func activeSeconds(s Session, now int64) int64 {
	end := now
	if s.Status == SessionPaused {
		end = s.PausedAt
	}
	return min(max(0, end-s.StartedAt-s.PausedTotal), s.TotalSeconds)
}

// openCharge — стоимость сыгранного по открытому тарифу. До пересадки — base_amount за base_seconds,
// дальше — по текущей ставке.
func openCharge(s Session, seconds int64) float64 {
	return round2(s.BaseAmount + float64(max(0, seconds-s.BaseSeconds))/60*s.Rate)
}

// prepaidCost — сколько из предоплаты «съело» сыгранное время. После пересадки остаток денег
// распределяется по оставшемуся (пересчитанному) времени.
func prepaidCost(s Session, seconds int64) float64 {
	if s.TotalSeconds <= s.BaseSeconds {
		return s.TotalAmount
	}
	part := float64(min(max(0, seconds-s.BaseSeconds), s.TotalSeconds-s.BaseSeconds)) / float64(s.TotalSeconds-s.BaseSeconds)
	return round2(s.BaseAmount + (s.TotalAmount-s.BaseAmount)*part)
}

// syncBalanceLimit подгоняет конец сеанса «с баланса» под текущий баланс клиента.
func syncBalanceLimit(q Q, clientID int64) error {
	open, err := openSessionsOf(q, clientID)
	if err != nil {
		return err
	}
	bal, err := clientBalance(q, clientID)
	if err != nil {
		return err
	}
	st := loadSettings(q)
	for _, s := range open {
		if !s.BalanceLimited || s.Rate <= 0 {
			continue
		}
		total := s.BaseSeconds + affordableSeconds(bal-s.BaseAmount, s.Rate, st)
		if st.MaxMinutes > 0 {
			total = min(total, st.MaxMinutes*60)
		}
		if err := run(q, "UPDATE sessions SET total_seconds = ?, ends_at = ?, low_notified = 0 WHERE id = ?",
			total, s.StartedAt+s.PausedTotal+total, s.ID); err != nil {
			return err
		}
	}
	return nil
}

func affordableSeconds(balance, rate float64, st Settings) int64 {
	sec := int64(math.Min(math.Max(0, balance)/rate*60, float64(maxSessionSeconds)))
	if st.MaxMinutes > 0 {
		sec = min(sec, st.MaxMinutes*60)
	}
	return sec
}

type startParams struct {
	PCID     int64   `json:"pc_id"`
	TariffID int64   `json:"tariff_id"`
	ClientID int64   `json:"client_id"`
	Minutes  int64   `json:"minutes"`
	Amount   float64 `json:"amount"`
	Method   string  `json:"method"`
	Note     string  `json:"note"`
	// промокод на скидку (необязательно)
	PromoCode string `json:"promo_code"`
	userID    int64
}

func checkPCReady(q Q, pcID int64, needOnline bool) error {
	var online, maintenance int
	err := q.QueryRow("SELECT is_online, maintenance FROM pcs WHERE id = ?", pcID).Scan(&online, &maintenance)
	if errors.Is(err, sql.ErrNoRows) {
		return fail(404, "ПК не найден")
	}
	if err != nil {
		return err
	}
	if maintenance == 1 {
		return fail(400, "ПК в обслуживании — сеанс запустить нельзя")
	}
	if needOnline && online == 0 {
		return fail(400, "ПК выключен или недоступен")
	}
	s, err := activeSessionOnPC(q, pcID)
	if err != nil {
		return err
	}
	if s != nil {
		return fail(409, "На этом ПК уже идёт сеанс")
	}
	return nil
}

func insertSession(q Q, p startParams, tariffID, seconds int64, amount, rate float64, open, limited bool) (int64, error) {
	now := nowUnix()
	id, err := q.Insert(`
		INSERT INTO sessions (pc_id, client_id, tariff_id, user_id, shift_id, started_at, ends_at, status, total_seconds, total_amount, note, open, rate, balance_limited)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.PCID, p.ClientID, tariffID, p.userID, currentShift(q), now, now+seconds, SessionActive, seconds, amount, p.Note,
		boolToInt(open), rate, boolToInt(limited))
	if err != nil {
		return 0, err
	}
	return id, run(q, "UPDATE pcs SET status = 'busy', current_session_id = ? WHERE id = ?", id, p.PCID)
}

// takePayment проводит предоплату времени: баланс, касса, журнал, бонусы.
func takePayment(q Q, st Settings, t Tariff, s txRecord) error {
	if err := requireShift(q, st, s.Method); err != nil {
		return err
	}
	s.Kind = TxTopup
	if t.Kind == TariffPackage {
		s.Kind = TxPackage
	}
	switch s.Method {
	case "balance":
		s.Kind = TxBalancePay
		if err := spendBalance(q, s.ClientID, s.Amount); err != nil {
			return err
		}
	case "bonus":
		s.Kind = TxBonusPay
		if err := spendBonus(q, s.ClientID, s.Amount); err != nil {
			return err
		}
	}
	if err := record(q, s); err != nil {
		return err
	}
	return addBonus(q, st, s.ClientID, s.Method, s.Amount)
}

// startSession запускает сеанс администратором: предоплата или открытый тариф.
func startSession(q Q, p startParams) (Session, error) {
	if p.Method == "" {
		p.Method = "cash"
	}
	if !validMethod(p.Method) {
		return Session{}, fail(400, "Неизвестный способ оплаты")
	}
	st := loadSettings(q)
	if err := checkPCReady(q, p.PCID, true); err != nil {
		return Session{}, err
	}
	if err := arriveIfBooked(q, p.PCID, p.ClientID); err != nil { // предоплата брони — на баланс, ей можно платить
		return Session{}, err
	}
	t, err := resolveTariff(q, st, p.TariffID, p.PCID)
	if err == nil {
		t, err = sellNow(t, nowUnix(), 0)
	}
	if err != nil {
		return Session{}, err
	}
	disc, promo, err := bestDiscount(q, p.ClientID, p.PromoCode)
	if err != nil {
		return Session{}, err
	}
	factor := disc.factor()
	if promo != nil {
		if err := usePromo(q, *promo, p.ClientID); err != nil {
			return Session{}, err
		}
	}

	if t.Kind == TariffOpen {
		seconds := maxSessionSeconds
		if p.Minutes > 0 {
			seconds = min(seconds, p.Minutes*60)
		}
		id, err := insertSession(q, p, t.ID, seconds, 0, minuteRate(t, st)*factor, true, false)
		if err != nil {
			return Session{}, err
		}
		return loadSession(q, id)
	}

	seconds, amount, err := priceTime(t, st, factor, p.Minutes, p.Amount)
	if err != nil {
		return Session{}, err
	}
	if err := checkMaxMinutes(st, seconds); err != nil {
		return Session{}, err
	}
	id, err := insertSession(q, p, t.ID, seconds, amount, 0, false, false)
	if err != nil {
		return Session{}, err
	}
	if err := takePayment(q, st, t, txRecord{SessionID: id, ClientID: p.ClientID, UserID: p.userID, PC: p.PCID,
		Amount: amount, Seconds: seconds, Method: p.Method, Note: p.Note}); err != nil {
		return Session{}, err
	}
	return loadSession(q, id)
}

// extendSession продлевает предоплаченный сеанс: пакетом (tariffID) или минутами.
func extendSession(q Q, id int64, p startParams) (seconds int64, amount float64, err error) {
	s, err := loadSession(q, id)
	if err != nil {
		return 0, 0, err
	}
	if s.Status == SessionEnded {
		return 0, 0, fail(400, "Сеанс уже завершён")
	}
	if s.Open {
		return 0, 0, fail(400, "Открытый тариф оплачивается по завершении — продлевать его не нужно")
	}
	if p.Method == "" {
		p.Method = "cash"
	}
	if !validMethod(p.Method) {
		return 0, 0, fail(400, "Неизвестный способ оплаты")
	}
	st := loadSettings(q)
	t, err := extendTariff(q, st, s, p.TariffID)
	if err != nil {
		return 0, 0, err
	}
	disc, promo, err := bestDiscount(q, s.ClientID, p.PromoCode)
	if err != nil {
		return 0, 0, err
	}
	factor := disc.factor()
	if promo != nil {
		if err := usePromo(q, *promo, s.ClientID); err != nil {
			return 0, 0, err
		}
	}
	seconds, amount, err = priceTime(t, st, factor, p.Minutes, p.Amount)
	if err != nil {
		return 0, 0, err
	}
	if err := checkMaxMinutes(st, s.TotalSeconds+seconds); err != nil {
		return 0, 0, err
	}
	if err := takePayment(q, st, t, txRecord{SessionID: id, ClientID: s.ClientID, UserID: p.userID, PC: s.PCID,
		Amount: amount, Seconds: seconds, Method: p.Method, Note: p.Note}); err != nil {
		return 0, 0, err
	}
	err = run(q, "UPDATE sessions SET ends_at = ends_at + ?, total_seconds = total_seconds + ?, total_amount = total_amount + ?, low_notified = 0 WHERE id = ?",
		seconds, seconds, amount, id)
	return seconds, amount, err
}

// penaltySession отнимает время у сеанса. Предоплата: время сокращается, деньги не возвращаются.
// Открытый тариф: к оплате добавляется стоимость этих минут (с баланса время уменьшится само).
// Возвращает, сколько секунд отнято и сколько добавлено к оплате.
func penaltySession(q Q, id, minutes int64) (seconds int64, amount float64, err error) {
	if minutes <= 0 || minutes > 24*60 {
		return 0, 0, fail(400, "Укажите штраф от 1 минуты до 24 часов")
	}
	s, err := loadSession(q, id)
	if err != nil {
		return 0, 0, err
	}
	if s.Status == SessionEnded {
		return 0, 0, fail(400, "Сеанс уже завершён")
	}
	seconds = minutes * 60
	if s.Open {
		amount = round2(float64(minutes) * s.Rate)
		if err := run(q, "UPDATE sessions SET base_amount = base_amount + ?, penalty_seconds = penalty_seconds + ? WHERE id = ?",
			amount, seconds, id); err != nil {
			return 0, 0, err
		}
		if s.BalanceLimited && s.ClientID > 0 {
			err = syncBalanceLimit(q, s.ClientID)
		}
		return seconds, amount, err
	}
	left := s.TotalSeconds - activeSeconds(s, nowUnix())
	if left <= 0 {
		return 0, 0, fail(400, "Время уже закончилось")
	}
	seconds = min(seconds, left)
	err = run(q, "UPDATE sessions SET ends_at = ends_at - ?, total_seconds = total_seconds - ?, penalty_seconds = penalty_seconds + ? WHERE id = ?",
		seconds, seconds, seconds, id)
	return seconds, 0, err
}

// extendTariff: явный тариф → почасовой тариф сеанса → поминутная цена ПК.
func extendTariff(q Q, st Settings, s Session, tariffID int64) (Tariff, error) {
	if tariffID > 0 {
		t, err := resolveTariff(q, st, tariffID, s.PCID)
		if err == nil && t.Kind == TariffOpen {
			err = fail(400, "Нельзя продлить сеанс открытым тарифом")
		}
		if err != nil {
			return t, err
		}
		end := s.EndsAt
		if s.Status == SessionPaused { // на паузе конец сеанса отодвигается
			end += nowUnix() - s.PausedAt
		}
		return sellNow(t, nowUnix(), end)
	}
	if t, ok := loadTariff(q, s.TariffID); ok && t.Kind != TariffPackage {
		return withZonePrice(q, t, pcZoneID(q, s.PCID)), nil
	}
	return minuteTariff(q, st, s.PCID), nil
}

type finishResult struct {
	Seconds int64   // сыграно
	Amount  float64 // стоимость сыгранного
	Refund  float64 // возврат предоплаты
	// RefundTo: "balance" — на баланс клиента, "cash"/"card" — выдать гостю
	RefundTo string
	Due      float64 // осталось оплатить в кассе
}

// finishSession завершает сеанс и закрывает расчёты. userID = 0 — таймер или сам клиент.
func finishSession(q Q, id, userID int64) (finishResult, error) {
	var res finishResult
	s, err := loadSession(q, id)
	if err != nil {
		return res, err
	}
	if s.Status == SessionEnded {
		return res, fail(400, "Сеанс уже завершён")
	}
	now := nowUnix()
	res.Seconds = activeSeconds(s, now)

	// завершаем до расчётов, чтобы сеанс не учитывался в «наигранном» клиента
	if err := run(q, "UPDATE sessions SET status = 'ended', ended_at = ?, ended_by = ? WHERE id = ?", now, userID, id); err != nil {
		return res, err
	}

	if s.Open {
		res.Amount = openCharge(s, res.Seconds)
		res.Due = res.Amount
		if s.ClientID > 0 {
			// клиента могли удалить — тогда вся сумма остаётся к оплате
			if bal, err := clientBalance(q, s.ClientID); err == nil {
				if part := math.Min(math.Max(0, bal), res.Amount); part > 0 {
					if err := changeBalance(q, s.ClientID, -part); err != nil {
						return res, err
					}
					if err := record(q, txRecord{Kind: TxBalancePay, SessionID: id, ClientID: s.ClientID, UserID: userID, PC: s.PCID,
						Amount: part, Seconds: res.Seconds, Method: "balance", Note: "Открытый тариф: оплата по завершении"}); err != nil {
						return res, err
					}
					res.Due = round2(res.Amount - part)
				}
			}
		}
	} else {
		res.Amount = prepaidCost(s, res.Seconds)
		res.Refund = math.Max(0, round2(s.TotalAmount-res.Amount))
		if res.Refund > 0 {
			if res.RefundTo, err = refundPrepaid(q, s, userID, res.Refund); err != nil {
				return res, err
			}
		}
	}

	if err := run(q, "UPDATE sessions SET final_seconds = ?, final_amount = ?, due_amount = ? WHERE id = ?",
		res.Seconds, res.Amount, res.Due, id); err != nil {
		return res, err
	}
	return res, run(q, "UPDATE pcs SET status = 'free', current_session_id = 0 WHERE id = ? AND current_session_id = ?", s.PCID, id)
}

// refundPrepaid: клиенту — на баланс; гостю — тем же способом, каким платил.
func refundPrepaid(q Q, s Session, userID int64, refund float64) (string, error) {
	rec := txRecord{Kind: TxRefund, SessionID: s.ID, ClientID: s.ClientID, UserID: userID, PC: s.PCID, Amount: refund, Method: "balance", Note: "Возврат за неиспользованное время"}
	if s.ClientID > 0 {
		if err := changeBalance(q, s.ClientID, refund); err == nil {
			return "balance", record(q, rec)
		}
	}
	var cash float64
	if err := q.QueryRow("SELECT COALESCE(SUM(amount),0) FROM transactions WHERE session_id = ? AND kind IN ('topup','package') AND method = 'cash'", s.ID).Scan(&cash); err != nil {
		return "", err
	}
	to := "card"
	if part := round2(math.Min(cash, refund)); part > 0 {
		rec.Method, rec.Amount, to = "cash", part, "cash"
		if err := record(q, rec); err != nil {
			return "", err
		}
		refund = round2(refund - part)
	}
	if refund > 0 {
		rec.Method, rec.Amount = "card", refund
		return to, record(q, rec)
	}
	return to, nil
}

// payDue принимает оплату за завершённый открытый сеанс; method "writeoff" — списать долг.
func payDue(q Q, id, userID int64, method string) (float64, error) {
	s, err := loadSession(q, id)
	if err != nil {
		return 0, err
	}
	if s.DueAmount <= 0 {
		return 0, fail(400, "Сеанс уже оплачен")
	}
	rec := txRecord{Kind: TxPostpay, SessionID: id, ClientID: s.ClientID, UserID: userID, PC: s.PCID,
		Amount: s.DueAmount, Seconds: s.FinalSeconds, Method: method, Note: "Оплата открытого тарифа"}
	st := loadSettings(q)
	switch {
	case method == "writeoff":
		rec.Kind, rec.Method, rec.Note = TxWriteoff, "none", "Долг списан"
	case validCashMethod(method):
		if err := requireShift(q, st, method); err != nil {
			return 0, err
		}
	case method == "balance":
		rec.Kind = TxBalancePay
		if err := spendBalance(q, s.ClientID, s.DueAmount); err != nil {
			return 0, err
		}
	case method == "bonus":
		rec.Kind = TxBonusPay
		if err := spendBonus(q, s.ClientID, s.DueAmount); err != nil {
			return 0, err
		}
	default:
		return 0, fail(400, "Неизвестный способ оплаты")
	}
	if err := record(q, rec); err != nil {
		return 0, err
	}
	if err := addBonus(q, st, s.ClientID, method, s.DueAmount); err != nil {
		return 0, err
	}
	return s.DueAmount, run(q, "UPDATE sessions SET due_amount = 0 WHERE id = ?", id)
}

func pauseSession(q Q, id int64) error {
	return run(q, "UPDATE sessions SET paused_at = ?, status = 'paused' WHERE id = ? AND status = 'active'", nowUnix(), id)
}

func resumeSession(q Q, id int64) error {
	s, err := loadSession(q, id)
	if err != nil {
		return err
	}
	if s.Status != SessionPaused {
		return fail(400, "Сеанс не на паузе")
	}
	d := max(0, nowUnix()-s.PausedAt)
	return run(q, "UPDATE sessions SET paused_at = 0, status = 'active', ends_at = ends_at + ?, paused_total = paused_total + ? WHERE id = ?", d, d, id)
}

// --- Итоги кассы ---

type Totals struct {
	Time     float64 `json:"time_total"`    // время: наличные + карта − возвраты
	Deposits float64 `json:"deposit_total"` // пополнения балансов
	Goods    float64 `json:"goods_total"`   // товары за наличные и карту
	Cash     float64 `json:"total_cash"`
	Card     float64 `json:"total_card"`
	Balance  float64 `json:"total_balance"` // потрачено с балансов (в выручку не входит)
	Bonus    float64 `json:"total_bonus"`   // оплачено бонусами (в выручку не входит)
	Sales    float64 `json:"total_sales"`   // выручка = наличные + карта
}

// calcTotals считает итоги по условиям для transactions и sales (пустое salesWhere — без товаров).
func calcTotals(q Q, txWhere string, txArgs []any, salesWhere string, salesArgs []any) (Totals, error) {
	var t Totals
	add := func(method string, v float64, group *float64) {
		switch method {
		case "cash":
			t.Cash += v
		case "card":
			t.Card += v
		default:
			return
		}
		*group += v
	}
	scan := func(query string, args []any, fn func(kind, method string, v float64)) error {
		rows, err := q.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kind, method string
			var v float64
			if err := rows.Scan(&kind, &method, &v); err != nil {
				return err
			}
			fn(kind, method, v)
		}
		return rows.Err()
	}
	err := scan("SELECT t.kind, t.method, SUM(t.amount) FROM transactions t WHERE "+txWhere+" GROUP BY t.kind, t.method", txArgs, func(kind, method string, v float64) {
		switch kind {
		case TxTopup, TxPackage, TxPostpay:
			add(method, v, &t.Time)
		case TxRefund:
			add(method, -v, &t.Time)
		case TxClientDeposit:
			add(method, v, &t.Deposits)
		case TxBalancePay:
			t.Balance += v
		case TxBonusPay:
			t.Bonus += v
		}
	})
	if err != nil {
		return t, err
	}
	if salesWhere != "" {
		err = scan("SELECT '', s.method, SUM(s.amount) FROM sales s WHERE "+salesWhere+" GROUP BY s.method", salesArgs, func(_, method string, v float64) {
			switch method {
			case "balance":
				t.Balance += v
			case "bonus":
				t.Bonus += v
			}
			add(method, v, &t.Goods)
		})
	}
	for _, p := range []*float64{&t.Time, &t.Deposits, &t.Goods, &t.Cash, &t.Card, &t.Balance, &t.Bonus} {
		*p = round2(*p)
	}
	t.Sales = round2(t.Cash + t.Card)
	return t, err
}

func shiftTotals(q Q, shiftID int64) (Totals, error) {
	a := []any{shiftID}
	return calcTotals(q, "t.shift_id = ?", a, "s.shift_id = ?", a)
}

// fixOpenRates — открытым сеансам, начатым до обновления, проставляет ставку.
func fixOpenRates() {
	list, err := querySessions(db, "WHERE s.open = 1 AND s.rate = 0 AND s.status IN ('active','paused')")
	if err != nil {
		return
	}
	st := getSettings()
	for _, s := range list {
		t, ok := loadTariff(db, s.TariffID)
		if !ok {
			t = minuteTariff(db, st, s.PCID)
		}
		factor, _ := clientFactor(db, s.ClientID)
		db.Exec("UPDATE sessions SET rate = ?, balance_limited = ? WHERE id = ?",
			minuteRate(t, st)*factor, boolToInt(s.ClientID > 0 && s.TotalSeconds < maxSessionSeconds), s.ID)
	}
}

// --- Пересадка ---

type moveResult struct {
	From, To         string
	OldLeft, NewLeft int64 // остаток времени до и после (для предоплаты)
	OldRate, NewRate float64
	Warning          string
}

// moveSession пересаживает игрока на другой ПК. Сыгранное фиксируется, остаток пересчитывается
// по цене нового ПК: в зоне дороже времени становится меньше, дешевле — больше.
// Открытый тариф с момента пересадки считается по новой ставке.
func moveSession(q Q, id, toPC int64) (moveResult, error) {
	var res moveResult
	s, err := loadSession(q, id)
	if err != nil {
		return res, err
	}
	if s.Status != SessionActive && s.Status != SessionPaused {
		return res, fail(400, "Сеанс уже завершён")
	}
	if s.PCID == toPC {
		return res, fail(400, "Игрок уже за этим ПК")
	}
	if err := checkPCReady(q, toPC, true); err != nil {
		return res, err
	}
	st := loadSettings(q)
	r0, r1 := minuteRate(minuteTariff(q, st, s.PCID), st), minuteRate(minuteTariff(q, st, toPC), st)
	ratio := 1.0
	if r0 > 0 && r1 > 0 {
		ratio = r0 / r1
	}
	played := activeSeconds(s, nowUnix())
	res.From = s.PCName
	q.QueryRow("SELECT name FROM pcs WHERE id = ?", toPC).Scan(&res.To)

	var base float64
	total, rate := s.TotalSeconds, s.Rate
	if s.Open {
		base = openCharge(s, played)
		rate = round2(s.Rate/ratio*10000) / 10000
		res.OldRate, res.NewRate = s.Rate*60, rate*60 // лимит времени открытого сеанса не меняется
	} else {
		base = prepaidCost(s, played)
		left := max(0, s.TotalSeconds-played)
		res.OldLeft, res.NewLeft = left, int64(float64(left)*ratio)
		total = played + res.NewLeft
	}
	// конец сеанса сдвигается вместе с остатком; на паузе остаток считается от paused_at
	endsAt := s.StartedAt + s.PausedTotal + total
	if s.Status == SessionPaused {
		endsAt = s.PausedAt + (total - played)
	}
	if err := run(q, "UPDATE sessions SET pc_id = ?, base_seconds = ?, base_amount = ?, total_seconds = ?, ends_at = ?, rate = ?, low_notified = 0 WHERE id = ?",
		toPC, played, base, total, endsAt, rate, id); err != nil {
		return res, err
	}
	if err := run(q, "UPDATE pcs SET status = 'free', current_session_id = 0 WHERE id = ? AND current_session_id = ?", s.PCID, id); err != nil {
		return res, err
	}
	if err := run(q, "UPDATE pcs SET status = 'busy', current_session_id = ? WHERE id = ?", id, toPC); err != nil {
		return res, err
	}
	if s.Open && s.BalanceLimited && s.ClientID > 0 {
		if err := syncBalanceLimit(q, s.ClientID); err != nil {
			return res, err
		}
	}
	if moved, err := loadSession(q, id); err == nil {
		res.Warning = bookingWarningQ(q, moved)
	}
	return res, nil
}
