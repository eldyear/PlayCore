package main

import (
	"math"
	"net/http"
	"strings"
	"time"
)

// Лояльность.
//   - Уровни: по сумме, которую клиент реально заплатил (наличные и карта, за вычетом возвратов).
//     У уровня своя скидка и, если задан, свой процент кэшбэка.
//   - Кэшбэк: бонусы с каждой оплаты наличными или картой — время, пополнение, товары.
//   - Бонусами можно платить напрямую: 1 бонус = 1 сом. В выручку это не входит (как и оплата с баланса).
//   - Акции: счастливые часы (скидка по расписанию), промокоды (скидка на сеанс или бонусы),
//     бонус за первое пополнение.
//   - Скидки не складываются: действует самая большая.

type Level struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	MinSpent        float64 `json:"min_spent"`
	DiscountPercent float64 `json:"discount_percent"`
	BonusPercent    float64 `json:"bonus_percent"` // 0 — общий процент кэшбэка
}

const (
	PromoHappyHours   = "happy_hours"
	PromoCode         = "code"
	PromoFirstDeposit = "first_deposit"
)

type Promo struct {
	ID              int64   `json:"id"`
	Kind            string  `json:"kind"`
	Name            string  `json:"name"`
	Code            string  `json:"code"`
	DiscountPercent float64 `json:"discount_percent"`
	BonusPoints     int64   `json:"bonus_points"`
	BonusPercent    float64 `json:"bonus_percent"`
	Days            string  `json:"days"`     // дни недели 1–7 (пн–вс), пусто — каждый день
	FromMin         int64   `json:"from_min"` // минуты от полуночи
	ToMin           int64   `json:"to_min"`
	StartsAt        int64   `json:"starts_at"`
	EndsAt          int64   `json:"ends_at"`
	MaxUses         int64   `json:"max_uses"`
	ClientsOnly     bool    `json:"clients_only"` // код на скидку — только клиентам с аккаунтом
	Uses            int64   `json:"uses"`
	Active          bool    `json:"active"`
}

const TxBonusPay = "bonus_pay" // оплата бонусами (не выручка)

func migrateLoyalty() {
	createTable(`CREATE TABLE IF NOT EXISTS levels (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		min_spent REAL NOT NULL DEFAULT 0,
		discount_percent REAL NOT NULL DEFAULT 0,
		bonus_percent REAL NOT NULL DEFAULT 0
	)`)
	createTable(`CREATE TABLE IF NOT EXISTS promos (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		kind TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		code TEXT NOT NULL DEFAULT '',
		discount_percent REAL NOT NULL DEFAULT 0,
		bonus_points INTEGER NOT NULL DEFAULT 0,
		bonus_percent REAL NOT NULL DEFAULT 0,
		days TEXT NOT NULL DEFAULT '',
		from_min INTEGER NOT NULL DEFAULT 0,
		to_min INTEGER NOT NULL DEFAULT 0,
		starts_at INTEGER NOT NULL DEFAULT 0,
		ends_at INTEGER NOT NULL DEFAULT 0,
		max_uses INTEGER NOT NULL DEFAULT 0,
		uses INTEGER NOT NULL DEFAULT 0,
		active INTEGER NOT NULL DEFAULT 1
	)`)
	createTable(`CREATE TABLE IF NOT EXISTS promo_uses (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		promo_id INTEGER NOT NULL,
		client_id INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL DEFAULT 0
	)`)
	ensureColumn("promos", "clients_only", "INTEGER NOT NULL DEFAULT 0")
	ensureColumn("sales", "client_id", "INTEGER NOT NULL DEFAULT 0")
}

// --- Сумма трат и уровень ---

// spentSQL — реальные деньги клиента (наличные и карта) по client_id; два параметра: id, id.
const spentSQL = `(
	COALESCE((SELECT SUM(CASE WHEN t.kind = 'refund' THEN -t.amount ELSE t.amount END) FROM transactions t
		WHERE t.client_id = ? AND t.method IN ('cash','card') AND t.kind IN ('topup','package','postpay','client_deposit','refund')), 0)
	+ COALESCE((SELECT SUM(s.amount) FROM sales s WHERE s.client_id = ? AND s.method IN ('cash','card')), 0))`

func clientSpent(q Q, clientID int64) float64 {
	var v float64
	q.QueryRow("SELECT "+spentSQL, clientID, clientID).Scan(&v)
	return round2(v)
}

func loadLevels(q Q) ([]Level, error) {
	rows, err := q.Query("SELECT id, name, min_spent, discount_percent, bonus_percent FROM levels ORDER BY min_spent, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Level{}
	for rows.Next() {
		var l Level
		if err := rows.Scan(&l.ID, &l.Name, &l.MinSpent, &l.DiscountPercent, &l.BonusPercent); err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

// levelFor — самый высокий уровень, до которого клиент дорос.
func levelFor(levels []Level, spent float64) (Level, bool) {
	var best Level
	found := false
	for _, l := range levels {
		if spent >= l.MinSpent && (!found || l.MinSpent >= best.MinSpent) {
			best, found = l, true
		}
	}
	return best, found
}

func clientLevel(q Q, clientID int64) (Level, bool) {
	if clientID <= 0 {
		return Level{}, false
	}
	levels, err := loadLevels(q)
	if err != nil || len(levels) == 0 {
		return Level{}, false
	}
	return levelFor(levels, clientSpent(q, clientID))
}

// --- Скидки ---

func loadPromos(q Q, where string, args ...any) ([]Promo, error) {
	rows, err := q.Query(`SELECT id, kind, name, code, discount_percent, bonus_points, bonus_percent, days, from_min, to_min,
		starts_at, ends_at, max_uses, uses, active, clients_only FROM promos `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Promo{}
	for rows.Next() {
		var p Promo
		var active, clientsOnly int
		if err := rows.Scan(&p.ID, &p.Kind, &p.Name, &p.Code, &p.DiscountPercent, &p.BonusPoints, &p.BonusPercent, &p.Days,
			&p.FromMin, &p.ToMin, &p.StartsAt, &p.EndsAt, &p.MaxUses, &p.Uses, &active, &clientsOnly); err != nil {
			return nil, err
		}
		p.Active, p.ClientsOnly = active == 1, clientsOnly == 1
		list = append(list, p)
	}
	return list, rows.Err()
}

// running — акция действует сейчас (период, лимит использований).
func (p Promo) running(now int64) bool {
	return p.Active && (p.StartsAt == 0 || now >= p.StartsAt) && (p.EndsAt == 0 || now < p.EndsAt) &&
		(p.MaxUses == 0 || p.Uses < p.MaxUses)
}

// inHours — время внутри расписания счастливых часов (через полночь тоже: 22:00–02:00).
func (p Promo) inHours(t time.Time) bool {
	day := int(t.Weekday())
	if day == 0 {
		day = 7
	}
	if p.Days != "" && !strings.Contains(p.Days, itoa(int64(day))) {
		return false
	}
	return inMinutes(p.FromMin, p.ToMin, int64(t.Hour()*60+t.Minute()))
}

// happyHour — самая большая скидка счастливых часов, действующая сейчас.
func happyHour(q Q, now int64) (float64, string) {
	list, err := loadPromos(q, "WHERE kind = ? AND active = 1", PromoHappyHours)
	if err != nil {
		return 0, ""
	}
	t := time.Unix(now, 0)
	var pct float64
	var name string
	for _, p := range list {
		if p.running(now) && p.inHours(t) && p.DiscountPercent > pct {
			pct, name = p.DiscountPercent, p.Name
		}
	}
	return pct, name
}

// findCode — действующий промокод. Клиент может воспользоваться им один раз.
func findCode(q Q, code string, clientID int64) (Promo, error) {
	code = strings.TrimSpace(code)
	list, err := loadPromos(q, "WHERE kind = ? AND LOWER(code) = LOWER(?)", PromoCode, code)
	if err != nil {
		return Promo{}, err
	}
	if code == "" || len(list) == 0 || !list[0].running(nowUnix()) {
		return Promo{}, fail(400, "Промокод не найден или больше не действует")
	}
	p := list[0]
	if p.ClientsOnly && clientID <= 0 {
		return p, fail(400, "Этот промокод — для клиентов с аккаунтом. Выберите клиента")
	}
	if clientID > 0 {
		var n int64
		q.QueryRow("SELECT COUNT(*) FROM promo_uses WHERE promo_id = ? AND client_id = ?", p.ID, clientID).Scan(&n)
		if n > 0 {
			return p, fail(400, "Этот промокод клиент уже использовал")
		}
	}
	return p, nil
}

func usePromo(q Q, p Promo, clientID int64) error {
	if err := run(q, "UPDATE promos SET uses = uses + 1 WHERE id = ?", p.ID); err != nil {
		return err
	}
	return run(q, "INSERT INTO promo_uses (promo_id, client_id, created_at) VALUES (?,?,?)", p.ID, clientID, nowUnix())
}

type discount struct {
	Percent float64 `json:"percent"`
	Reason  string  `json:"reason"`
}

func (d *discount) offer(pct float64, reason string) {
	pct = math.Min(100, math.Max(0, pct))
	if pct > d.Percent {
		d.Percent, d.Reason = pct, reason
	}
}

func (d discount) factor() float64 { return 1 - d.Percent/100 }

// bestDiscount — самая большая из скидок: личная, уровня, счастливые часы, промокод.
func bestDiscount(q Q, clientID int64, code string) (discount, *Promo, error) {
	var d discount
	if clientID > 0 {
		var personal float64
		if err := q.QueryRow("SELECT discount_percent FROM clients WHERE id = ?", clientID).Scan(&personal); err != nil {
			return d, nil, fail(404, "Клиент не найден")
		}
		d.offer(personal, "личная скидка")
		if l, ok := clientLevel(q, clientID); ok {
			d.offer(l.DiscountPercent, "уровень «"+l.Name+"»")
		}
	}
	if pct, name := happyHour(q, nowUnix()); pct > 0 {
		d.offer(pct, name)
	}
	var promo *Promo
	if strings.TrimSpace(code) != "" {
		p, err := findCode(q, code, clientID)
		if err != nil {
			return d, nil, err
		}
		if p.DiscountPercent <= 0 {
			return d, nil, fail(400, "Этот промокод начисляет бонусы, а не скидку: введите его в карточке клиента")
		}
		d.offer(p.DiscountPercent, "промокод "+p.Code)
		if d.Reason == "промокод "+p.Code {
			promo = &p // засчитываем код, только если его скидка оказалась самой большой
		}
	}
	return d, promo, nil
}

// --- Бонусы ---

// bonusRate — процент кэшбэка клиента: уровня, если задан, иначе общий.
func bonusRate(q Q, st Settings, clientID int64) float64 {
	if l, ok := clientLevel(q, clientID); ok && l.BonusPercent > 0 {
		return l.BonusPercent / 100
	}
	return st.BonusRate
}

func addPoints(q Q, clientID, pts int64) error {
	if clientID <= 0 || pts <= 0 {
		return nil
	}
	return run(q, "UPDATE clients SET bonus_points = bonus_points + ? WHERE id = ?", pts, clientID)
}

// spendBonus списывает бонусы в оплату: 1 бонус = 1 сом, дробная часть округляется вверх.
func spendBonus(q Q, clientID int64, amount float64) error {
	if clientID <= 0 {
		return fail(400, "Бонусами может платить только клиент")
	}
	pts := int64(math.Ceil(round2(amount)))
	res, err := q.Exec("UPDATE clients SET bonus_points = bonus_points - ? WHERE id = ? AND bonus_points >= ?", pts, clientID, pts)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var have int64
		q.QueryRow("SELECT bonus_points FROM clients WHERE id = ?", clientID).Scan(&have)
		return fail(400, "Недостаточно бонусов: нужно "+itoa(pts)+", есть "+itoa(have))
	}
	return nil
}

// firstDepositBonus — бонус за первое пополнение баланса (если такая акция включена).
func firstDepositBonus(q Q, clientID int64, amount float64) error {
	var prev int64
	q.QueryRow("SELECT COUNT(*) FROM transactions WHERE client_id = ? AND kind = ?", clientID, TxClientDeposit).Scan(&prev)
	if prev > 1 { // текущее пополнение уже записано
		return nil
	}
	list, err := loadPromos(q, "WHERE kind = ? AND active = 1", PromoFirstDeposit)
	if err != nil {
		return err
	}
	var pct float64
	for _, p := range list {
		if p.running(nowUnix()) && p.BonusPercent > pct {
			pct = p.BonusPercent
		}
	}
	return addPoints(q, clientID, int64(amount*pct/100))
}

// applyCodeForClient — промокод на бонусы, введённый клиентом или кассиром.
func applyCodeForClient(q Q, clientID int64, code string) (int64, error) {
	if clientID <= 0 {
		return 0, fail(400, "Промокод на бонусы — только для клиентов с аккаунтом")
	}
	p, err := findCode(q, code, clientID)
	if err != nil {
		return 0, err
	}
	if p.BonusPoints <= 0 {
		return 0, fail(400, "Этот промокод даёт скидку на сеанс: укажите его при посадке")
	}
	if err := addPoints(q, clientID, p.BonusPoints); err != nil {
		return 0, err
	}
	if err := record(q, txRecord{Kind: TxBonus, ClientID: clientID, Amount: 0, Method: "bonus", Note: "Промокод " + p.Code + ": +" + itoa(p.BonusPoints) + " бонусов"}); err != nil {
		return 0, err
	}
	return p.BonusPoints, usePromo(q, p, clientID)
}

// --- API ---

func loyaltyHandler(w http.ResponseWriter, r *http.Request) {
	levels, err := loadLevels(db)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	promos, err := loadPromos(db, "ORDER BY id")
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	pct, name := happyHour(db, nowUnix())
	writeJSON(w, 200, map[string]interface{}{"levels": levels, "promos": promos, "bonus_rate": getSettings().BonusRate,
		"happy_now": map[string]interface{}{"percent": pct, "name": name}})
}

func levelSaveHandler(w http.ResponseWriter, r *http.Request) {
	id, _ := parseID(r)
	var l Level
	if err := jsonDecode(r, &l); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	l.Name = strings.TrimSpace(l.Name)
	if l.Name == "" || l.MinSpent < 0 || l.DiscountPercent < 0 || l.DiscountPercent > 100 || l.BonusPercent < 0 || l.BonusPercent > 100 {
		writeErr(w, 400, "Укажите название, порог трат и проценты от 0 до 100")
		return
	}
	var err error
	if id > 0 {
		_, err = db.Exec("UPDATE levels SET name = ?, min_spent = ?, discount_percent = ?, bonus_percent = ? WHERE id = ?", l.Name, l.MinSpent, l.DiscountPercent, l.BonusPercent, id)
	} else {
		id, err = insertID("INSERT INTO levels (name, min_spent, discount_percent, bonus_percent) VALUES (?,?,?,?)", l.Name, l.MinSpent, l.DiscountPercent, l.BonusPercent)
	}
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	logAction(r, "level_save", "Уровень «"+l.Name+"» от "+moneyStr(l.MinSpent)+" · скидка "+itoa(int64(l.DiscountPercent))+"%")
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

func levelDeleteHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	db.Exec("DELETE FROM levels WHERE id = ?", id)
	logAction(r, "level_delete", "Уровень #"+itoa(id)+" удалён")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func promoSaveHandler(w http.ResponseWriter, r *http.Request) {
	id, _ := parseID(r)
	var p Promo
	if err := jsonDecode(r, &p); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	p.Name, p.Code = strings.TrimSpace(p.Name), strings.TrimSpace(p.Code)
	switch {
	case p.DiscountPercent < 0 || p.DiscountPercent > 100 || p.BonusPercent < 0 || p.BonusPercent > 100 || p.BonusPoints < 0:
		writeErr(w, 400, "Проценты — от 0 до 100, бонусы — не меньше нуля")
		return
	case p.Kind == PromoHappyHours && (p.DiscountPercent <= 0 || p.FromMin < 0 || p.ToMin > 1440 || p.FromMin == p.ToMin):
		writeErr(w, 400, "Укажите скидку и часы действия")
		return
	case p.Kind == PromoCode && (p.Code == "" || (p.DiscountPercent <= 0 && p.BonusPoints <= 0)):
		writeErr(w, 400, "Укажите код и что он даёт: скидку или бонусы")
		return
	case p.Kind == PromoFirstDeposit && p.BonusPercent <= 0:
		writeErr(w, 400, "Укажите процент бонуса за первое пополнение")
		return
	case p.Kind != PromoHappyHours && p.Kind != PromoCode && p.Kind != PromoFirstDeposit:
		writeErr(w, 400, "Неизвестный вид акции")
		return
	}
	if p.Kind == PromoCode {
		var other int64
		if db.QueryRow("SELECT id FROM promos WHERE kind = ? AND LOWER(code) = LOWER(?) AND id <> ?", PromoCode, p.Code, id).Scan(&other) == nil {
			writeErr(w, 409, "Такой промокод уже есть")
			return
		}
	}
	if p.Name == "" {
		p.Name = map[string]string{PromoHappyHours: "Счастливые часы", PromoCode: "Промокод " + p.Code, PromoFirstDeposit: "Бонус за первое пополнение"}[p.Kind]
	}
	var err error
	if id > 0 {
		_, err = db.Exec(`UPDATE promos SET kind=?, name=?, code=?, discount_percent=?, bonus_points=?, bonus_percent=?, days=?, from_min=?, to_min=?,
			starts_at=?, ends_at=?, max_uses=?, active=?, clients_only=? WHERE id=?`,
			p.Kind, p.Name, p.Code, p.DiscountPercent, p.BonusPoints, p.BonusPercent, p.Days, p.FromMin, p.ToMin, p.StartsAt, p.EndsAt, p.MaxUses, boolToInt(p.Active), boolToInt(p.ClientsOnly), id)
	} else {
		id, err = insertID(`INSERT INTO promos (kind, name, code, discount_percent, bonus_points, bonus_percent, days, from_min, to_min, starts_at, ends_at, max_uses, active, clients_only)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.Kind, p.Name, p.Code, p.DiscountPercent, p.BonusPoints, p.BonusPercent, p.Days, p.FromMin, p.ToMin, p.StartsAt, p.EndsAt, p.MaxUses, boolToInt(p.Active), boolToInt(p.ClientsOnly))
	}
	if err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	logAction(r, "promo_save", "Акция «"+p.Name+"»")
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

func promoDeleteHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	db.Exec("DELETE FROM promos WHERE id = ?", id)
	logAction(r, "promo_delete", "Акция #"+itoa(id)+" удалена")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// clientPromoHandler — кассир вводит промокод на бонусы в карточке клиента.
func clientPromoHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	var pts int64
	err := withTx(func(q Q) (err error) {
		pts, err = applyCodeForClient(q, id, req.Code)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_promo", "Клиент #"+itoa(id)+": промокод "+req.Code+" +"+itoa(pts)+" бонусов")
	writeJSON(w, 200, map[string]interface{}{"points": pts})
}
