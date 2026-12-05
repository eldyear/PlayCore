package main

import "testing"

func (e *env) points(id int64) float64 {
	var p int64
	db.QueryRow("SELECT bonus_points FROM clients WHERE id = ?", id).Scan(&p)
	return float64(p)
}

func (e *env) quote(body M) M {
	body["pc_id"] = e.pc
	return e.ok("POST", "/api/sessions/quote", body)
}

func TestLevelsGiveDiscountAndCashback(t *testing.T) {
	e := newEnv(t)
	e.ok("POST", "/api/levels", M{"name": "Серебро", "min_spent": 100, "discount_percent": 10, "bonus_percent": 10})
	c := e.client("Айбек", 0)
	e.eq("без уровня", e.quote(M{"client_id": c, "minutes": 60})["amount"], 60)

	e.ok("POST", "/api/clients/"+itoa(c)+"/deposit", M{"amount": 150, "method": "card"})
	e.eq("кэшбэк уровня", e.points(c), 15) // 10% вместо общих 5%
	q := e.quote(M{"client_id": c, "minutes": 60})
	e.eq("со скидкой уровня", q["amount"], 54)
	if q["discount"].(M)["reason"] != "уровень «Серебро»" {
		t.Fatal(q["discount"])
	}
	for _, cl := range e.ok("GET", "/api/clients", nil)["clients"].([]any) {
		if cm := cl.(M); cm["name"] == "Айбек" && (cm["level"] != "Серебро" || cm["spent"].(float64) != 150) {
			t.Fatalf("в списке: %v", cm)
		}
	}
}

func TestPayWithBonuses(t *testing.T) {
	e := newEnv(t)
	c := int64(e.ok("POST", "/api/clients", M{"name": "Бек", "password": "1", "bonus_points": 100})["id"].(float64))
	e.start(M{"client_id": c, "minutes": 60, "method": "bonus"})
	e.eq("бонусов осталось", e.points(c), 40)
	tot := e.totals()
	e.eq("выручка", tot["total_sales"], 0)
	e.eq("бонусами", tot["total_bonus"], 60)

	// не хватает — сеанс не запускается
	other := e.pcIn("PC2", 0)
	if code, _ := e.do("POST", "/api/sessions", M{"pc_id": other, "client_id": c, "minutes": 60, "method": "bonus"}, false); code != 400 {
		t.Fatalf("код %d", code)
	}
	// гость бонусами не платит
	if code, _ := e.do("POST", "/api/sessions", M{"pc_id": other, "minutes": 10, "method": "bonus"}, false); code != 400 {
		t.Fatalf("гость: код %d", code)
	}
}

func TestHappyHoursAndBestDiscountWins(t *testing.T) {
	e := newEnv(t)
	e.ok("POST", "/api/promos", M{"kind": "happy_hours", "name": "Утро", "discount_percent": 30, "from_min": 0, "to_min": 1440, "active": true})
	e.eq("гость в счастливые часы", e.quote(M{"minutes": 60})["amount"], 42)
	c := int64(e.ok("POST", "/api/clients", M{"name": "Тимур", "password": "1", "discount_percent": 50})["id"].(float64))
	e.eq("личная скидка больше", e.quote(M{"client_id": c, "minutes": 60})["amount"], 30)
}

func TestPromoCodes(t *testing.T) {
	e := newEnv(t)
	e.ok("POST", "/api/promos", M{"kind": "code", "code": "START", "discount_percent": 20, "active": true})
	e.ok("POST", "/api/promos", M{"kind": "code", "code": "GIFT", "bonus_points": 50, "active": true})
	c := e.client("Санжар", 0)

	e.eq("со скидкой по коду", e.quote(M{"client_id": c, "minutes": 60, "promo_code": "start"})["amount"], 48)
	e.fails(400, "POST", "/api/sessions/quote", M{"pc_id": e.pc, "minutes": 60, "promo_code": "NOPE"})
	e.ok("POST", "/api/clients/"+itoa(c)+"/deposit", M{"amount": 100, "method": "cash"})
	e.start(M{"client_id": c, "minutes": 60, "method": "balance", "promo_code": "START"})
	e.eq("баланс", e.balance(c), 52)
	other := e.pcIn("PC2", 0)
	e.fails(400, "POST", "/api/sessions", M{"pc_id": other, "client_id": c, "minutes": 10, "method": "cash", "promo_code": "START"})

	e.ok("POST", "/api/clients/"+itoa(c)+"/promo", M{"code": "gift"})
	e.eq("бонусы по коду", e.points(c), 55) // 5 кэшбэка за пополнение + 50
	e.fails(400, "POST", "/api/clients/"+itoa(c)+"/promo", M{"code": "GIFT"})
}

func TestFirstDepositBonusOnce(t *testing.T) {
	e := newEnv(t)
	e.ok("POST", "/api/promos", M{"kind": "first_deposit", "bonus_percent": 10, "active": true})
	c := e.client("Мээрим", 0)
	e.ok("POST", "/api/clients/"+itoa(c)+"/deposit", M{"amount": 200, "method": "cash"})
	e.eq("первое пополнение", e.points(c), 30) // 5% кэшбэк + 10% акция
	e.ok("POST", "/api/clients/"+itoa(c)+"/deposit", M{"amount": 100, "method": "cash"})
	e.eq("второе", e.points(c), 35)
}

func TestGoodsCashbackAndBonusPayment(t *testing.T) {
	e := newEnv(t)
	c := int64(e.ok("POST", "/api/clients", M{"name": "Данияр", "password": "1", "bonus_points": 10})["id"].(float64))
	p := int64(e.ok("POST", "/api/products", M{"name": "Кола", "price": 100, "stock": 5})["id"].(float64))
	e.ok("POST", "/api/products/"+itoa(p)+"/sell", M{"qty": 1, "method": "card", "client_id": c})
	e.eq("кэшбэк за товар", e.points(c), 15)
	e.fails(400, "POST", "/api/products/"+itoa(p)+"/sell", M{"qty": 1, "method": "bonus", "client_id": c})
	e.ok("POST", "/api/clients/"+itoa(c)+"/deposit", M{"amount": 2000, "method": "cash"}) // +100 бонусов
	e.ok("POST", "/api/products/"+itoa(p)+"/sell", M{"qty": 1, "method": "bonus", "client_id": c})
	e.eq("после оплаты бонусами", e.points(c), 15)
	e.eq("товары в выручке", e.totals()["goods_total"], 100)
}
