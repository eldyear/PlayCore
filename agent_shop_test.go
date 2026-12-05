package main

import "testing"

func TestLauncherOffersUseZoneAndDiscount(t *testing.T) {
	e := newEnv(t)
	e.ok("POST", "/api/levels", M{"name": "Серебро", "min_spent": 50, "discount_percent": 10})
	c := e.client("Айбек", 300)
	e.tariff(M{"name": "Пакет-тест", "kind": "package", "duration_minutes": 180, "package_price": 150})
	e.agentOK("POST", "/api/agent/client-login", M{"pc_id": e.pc, "login": "Айбек", "password": "123"})
	r := e.agentOK("GET", "/agent/offers/"+itoa(e.pc), nil)
	var pkg, hour M
	for _, o := range r["offers"].([]any) {
		om := o.(M)
		if om["name"] == "Пакет-тест" {
			pkg = om
		}
		if om["minutes"].(float64) == 90 && om["package"] == false {
			hour = om
		}
	}
	if pkg == nil || hour == nil {
		t.Fatalf("предложения: %v", r["offers"])
	}
	e.eq("пакет со скидкой уровня", pkg["price"], 135)
	e.eq("полтора часа со скидкой", hour["price"], 81)
	if lv := r["level"].(M); lv["name"] != "Серебро" {
		t.Fatalf("уровень: %v", lv)
	}
	_ = c
}

func TestLauncherBuyPackageFromSelfSession(t *testing.T) {
	e := newEnv(t)
	c := e.client("Бек", 300)
	pkg := e.tariff(M{"name": "Пакет-тест", "kind": "package", "duration_minutes": 180, "package_price": 150})
	e.agentOK("POST", "/api/agent/client-login", M{"pc_id": e.pc, "login": "Бек", "password": "123"})
	s, _ := activeSessionOnPC(db, e.pc)
	played(s.ID, 10) // 10 минут по балансу = 10 сом
	r := e.agentOK("POST", "/api/agent/buy-time", M{"pc_id": e.pc, "tariff_id": pkg})
	e.eq("пакет", r["amount"], 150)
	e.eq("баланс", e.balance(c), 140)
	n, _ := activeSessionOnPC(db, e.pc)
	if n == nil || n.Open || n.TotalSeconds != 180*60 {
		t.Fatalf("новый сеанс: %+v", n)
	}
	// продление оплаченного времени
	e.agentOK("POST", "/api/agent/buy-time", M{"pc_id": e.pc, "minutes": 60})
	e.eq("после продления", e.balance(c), 80)
	if n, _ = activeSessionOnPC(db, e.pc); n.TotalSeconds != 240*60 {
		t.Fatalf("время: %d", n.TotalSeconds)
	}
	// не хватает
	code, _ := e.do("POST", "/api/agent/buy-time", M{"pc_id": e.pc, "tariff_id": pkg}, true)
	if code != 400 {
		t.Fatalf("код %d", code)
	}
}

func TestLauncherBuyWithBonusesAndPromo(t *testing.T) {
	e := newEnv(t)
	e.ok("POST", "/api/promos", M{"kind": "code", "code": "GIFT", "bonus_points": 100, "active": true})
	c := e.client("Тимур", 10)
	e.agentOK("POST", "/api/agent/client-login", M{"pc_id": e.pc, "login": "Тимур", "password": "123"})
	e.agentOK("POST", "/api/agent/promo", M{"pc_id": e.pc, "code": "gift"})
	e.eq("бонусы", e.points(c), 100)
	e.agentOK("POST", "/api/agent/buy-time", M{"pc_id": e.pc, "minutes": 60, "pay": "bonus"})
	e.eq("бонусов осталось", e.points(c), 40)
	p := int64(e.ok("POST", "/api/products", M{"name": "Чай", "price": 30, "stock": 3})["id"].(float64))
	e.agentOK("POST", "/api/agent/buy", M{"pc_id": e.pc, "product_id": p, "pay": "bonus"})
	e.eq("после чая", e.points(c), 10)
	e.eq("баланс не тронут", e.balance(c), 10)
}

func TestGuestCannotBuyInLauncher(t *testing.T) {
	e := newEnv(t)
	e.start(M{"minutes": 30})
	if code, _ := e.do("POST", "/api/agent/buy-time", M{"pc_id": e.pc, "minutes": 60}, true); code != 400 {
		t.Fatalf("гость купил: %d", code)
	}
}
