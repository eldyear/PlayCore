package main

import "net/http"

// Покупка в лаунчере: игрок сам берёт пакет или время с баланса либо бонусами.
//   - Шёл «вход по балансу» (открытый сеанс) — он закрывается по факту, дальше идёт купленное время.
//   - Шло оплаченное время — оно продлевается.
//   - Цена — по зоне ПК, со скидкой клиента (уровень, личная, счастливые часы).

type Offer struct {
	TariffID int64   `json:"tariff_id"`
	Name     string  `json:"name"`
	Minutes  int64   `json:"minutes"`
	Price    float64 `json:"price"`
	Package  bool    `json:"package"`
}

type LevelInfo struct {
	Name      string  `json:"name"`
	Discount  float64 `json:"discount_percent"`
	Spent     float64 `json:"spent"`
	Next      string  `json:"next"`
	NextAt    float64 `json:"next_at"`
	Cashback  float64 `json:"cashback_percent"`
	Reason    string  `json:"discount_reason"`
	DiscountN float64 `json:"discount_now"`
}

// offersFor — пакеты и время для ПК с ценой для клиента.
func offersFor(q Q, pcID, clientID int64) ([]Offer, discount, error) {
	st := loadSettings(q)
	var from int64 // с какого момента пойдёт купленное время
	if cur, _ := activeSessionOnPC(q, pcID); cur != nil && !cur.Open {
		from = cur.EndsAt
	}
	disc, _, err := bestDiscount(q, clientID, "")
	if err != nil {
		return nil, disc, err
	}
	factor := disc.factor()
	list := []Offer{}
	rows, err := q.Query("SELECT id FROM tariffs WHERE active = 1 AND kind = ? ORDER BY duration_minutes, id", TariffPackage)
	if err != nil {
		return nil, disc, err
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
		t, err := resolveTariff(q, st, id, pcID)
		if err == nil {
			t, err = sellNow(t, nowUnix(), from)
		}
		if err != nil { // в том числе сейчас не продаётся
			continue
		}
		if sec, amount, err := priceTime(t, st, factor, 0, 0); err == nil {
			list = append(list, Offer{TariffID: id, Name: t.Name, Minutes: sec / 60, Price: amount, Package: true})
		}
	}
	t, err := resolveTariff(q, st, 0, pcID)
	if err == nil && t.Kind != TariffOpen {
		hasPkg := map[int64]bool{}
		for _, o := range list {
			hasPkg[o.Minutes] = true
		}
		for _, p := range st.DurationPresets {
			if p.Minutes <= 0 || hasPkg[p.Minutes] { // есть пакет той же длины — он и показан
				continue
			}
			if _, amount, err := priceTime(t, st, factor, p.Minutes, 0); err == nil {
				list = append(list, Offer{Name: p.Label, Minutes: p.Minutes, Price: amount})
			}
		}
	}
	return list, disc, nil
}

func levelInfo(q Q, clientID int64, disc discount) LevelInfo {
	st := loadSettings(q)
	info := LevelInfo{Spent: clientSpent(q, clientID), Cashback: bonusRate(q, st, clientID) * 100, Reason: disc.Reason, DiscountN: disc.Percent}
	levels, _ := loadLevels(q)
	if l, ok := levelFor(levels, info.Spent); ok {
		info.Name, info.Discount = l.Name, l.DiscountPercent
	}
	for _, l := range levels {
		if l.MinSpent > info.Spent {
			info.Next, info.NextAt = l.Name, l.MinSpent
			break
		}
	}
	return info
}

func agentOffersHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok || !checkPCAgentAuth(r, id) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	var clientID int64
	if cur, _ := activeSessionOnPC(db, id); cur != nil {
		clientID = cur.ClientID
	}
	offers, disc, err := offersFor(db, id, clientID)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	out := map[string]interface{}{"offers": offers}
	if clientID > 0 {
		out["level"] = levelInfo(db, clientID, disc)
	}
	writeJSON(w, 200, out)
}

func agentBuyTimeHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID     int64  `json:"pc_id"`
		TariffID int64  `json:"tariff_id"`
		Minutes  int64  `json:"minutes"`
		Pay      string `json:"pay"` // balance | bonus
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 || (req.TariffID <= 0 && req.Minutes <= 0) {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	if req.Pay != "bonus" {
		req.Pay = "balance"
	}
	var amount float64
	var seconds int64
	var who string
	err := withTx(func(q Q) error {
		cur, err := activeSessionOnPC(q, req.PCID)
		if err != nil {
			return err
		}
		if cur == nil || cur.ClientID <= 0 {
			return fail(400, "Войдите в аккаунт, чтобы купить время")
		}
		who = cur.ClientName
		if req.TariffID > 0 {
			if t, ok := loadTariff(q, req.TariffID); !ok || !t.Active || t.Kind != TariffPackage {
				return fail(400, "Пакет недоступен")
			}
		}
		p := startParams{PCID: req.PCID, ClientID: cur.ClientID, TariffID: req.TariffID, Minutes: req.Minutes, Method: req.Pay, Note: "Куплено в лаунчере"}
		if !cur.Open {
			seconds, amount, err = extendSession(q, cur.ID, p)
			return err
		}
		if !cur.BalanceLimited {
			return fail(400, "Открытый тариф оплачивается у администратора")
		}
		// вход по балансу: закрываем по факту и начинаем купленное время
		if _, err := finishSession(q, cur.ID, 0); err != nil {
			return err
		}
		s, err := startSession(q, p)
		seconds, amount = s.TotalSeconds, s.TotalAmount
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	how := map[string]string{"balance": "с баланса", "bonus": "бонусами"}[req.Pay]
	logAction(r, "client_buy_time", "«"+who+"» купил в лаунчере "+itoa(seconds/60)+" мин за "+moneyStr(amount)+" "+how)
	writeJSON(w, 200, map[string]interface{}{"seconds": seconds, "amount": amount})
}

// agentPromoHandler — клиент вводит в лаунчере промокод на бонусы.
func agentPromoHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PCID int64  `json:"pc_id"`
		Code string `json:"code"`
	}
	if err := jsonDecode(r, &req); err != nil || req.PCID <= 0 {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if !checkPCAgentAuth(r, req.PCID) {
		writeErr(w, 401, "Неверный токен агента")
		return
	}
	var pts int64
	err := withTx(func(q Q) error {
		cur, err := activeSessionOnPC(q, req.PCID)
		if err != nil {
			return err
		}
		if cur == nil || cur.ClientID <= 0 {
			return fail(400, "Войдите в аккаунт, чтобы применить промокод")
		}
		pts, err = applyCodeForClient(q, cur.ClientID, req.Code)
		return err
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "client_promo", "Промокод "+req.Code+" в лаунчере ПК #"+itoa(req.PCID)+": +"+itoa(pts)+" бонусов")
	writeJSON(w, 200, map[string]interface{}{"points": pts})
}
