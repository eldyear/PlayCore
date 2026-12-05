package main

import (
	"net/http/httptest"
	"testing"
)

// pcIn создаёт ПК в зоне и выводит его «на связь».
func (e *env) pcIn(name string, zoneID int64) int64 {
	e.t.Helper()
	r := e.ok("POST", "/api/pcs", M{"name": name, "zone_id": zoneID})
	id := int64(r["id"].(float64))
	req := httptest.NewRequest("GET", "/agent/status/"+itoa(id), nil)
	req.Header.Set("X-PC-Token", r["agent_token"].(string))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	if w.Code != 200 {
		e.t.Fatalf("статус ПК %s: %d", name, w.Code)
	}
	return id
}

func (e *env) zone(name string, perHour float64) int64 {
	return int64(e.ok("POST", "/api/zones", M{"name": name, "price_per_hour": perHour})["id"].(float64))
}

func TestZonePrices(t *testing.T) {
	e := newEnv(t)
	vip := e.zone("VIP", 120)
	vpc := e.pcIn("VIP1", vip)

	// почасовая цена зоны и цена по умолчанию (1 сом/мин) у основного зала
	e.eq("VIP час", e.ok("POST", "/api/sessions/quote", M{"pc_id": vpc, "minutes": 60})["amount"], 120)
	e.eq("основной час", e.ok("POST", "/api/sessions/quote", M{"pc_id": e.pc, "minutes": 60})["amount"], 60)

	// пакет со своей ценой для VIP
	pkg := e.tariff(M{"name": "3ч", "kind": "package", "duration_minutes": 180, "package_price": 135, "prices": M{itoa(vip): 200}})
	e.eq("пакет VIP", e.ok("POST", "/api/sessions/quote", M{"pc_id": vpc, "tariff_id": pkg})["amount"], 200)
	e.eq("пакет основной", e.ok("POST", "/api/sessions/quote", M{"pc_id": e.pc, "tariff_id": pkg})["amount"], 135)
	for _, t := range e.ok("GET", "/api/tariffs", nil)["tariffs"].([]any) {
		if tm := t.(M); tm["name"] == "3ч" {
			e.eq("цена VIP в списке", tm["prices"].(M)[itoa(vip)], 200)
		}
	}

	// зону с компьютерами удалить нельзя, переименование доходит до ПК
	e.fails(400, "DELETE", "/api/zones/"+itoa(vip), nil)
	e.ok("PUT", "/api/zones/"+itoa(vip), M{"name": "VIP-зал", "price_per_hour": 120})
	var zone string
	db.QueryRow("SELECT zone FROM pcs WHERE id = ?", vpc).Scan(&zone)
	if zone != "VIP-зал" {
		t.Fatalf("зона у ПК: %q", zone)
	}
}

func TestMovePrepaidRecalculatesTime(t *testing.T) {
	e := newEnv(t)
	vpc := e.pcIn("VIP1", e.zone("VIP", 120))
	id := e.start(M{"minutes": 60}) // гость, 60 сом за час в основном зале
	played(id, 30)

	dry := e.ok("POST", "/api/sessions/"+itoa(id)+"/move", M{"pc_id": vpc, "dry_run": true})
	e.eq("расчёт заранее", dry["new_left"], 900)
	if s, _ := activeSessionOnPC(db, e.pc); s == nil {
		t.Fatal("расчёт заранее пересадил игрока")
	}
	r := e.ok("POST", "/api/sessions/"+itoa(id)+"/move", M{"pc_id": vpc})
	e.eq("осталось было", r["old_left"], 1800)
	e.eq("осталось стало", r["new_left"], 900) // в VIP вдвое дороже — вдвое меньше времени
	if s, _ := activeSessionOnPC(db, vpc); s == nil || s.ID != id {
		t.Fatal("сеанс не на новом ПК")
	}
	if s, _ := activeSessionOnPC(db, e.pc); s != nil {
		t.Fatal("старый ПК не освободился")
	}
	// ушёл сразу: вернуть надо ровно неиспользованные 30 сом
	stop := e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)
	e.eq("сыграно на", stop["final_amount"], 30)
	e.eq("возврат", stop["refund"], 30)
}

func TestMoveOpenSwitchesRate(t *testing.T) {
	e := newEnv(t)
	vpc := e.pcIn("VIP1", e.zone("VIP", 120))
	id := e.start(M{"tariff_id": e.tariff(M{"name": "Открытый", "kind": "open", "price_per_hour": 60})})
	played(id, 30)
	e.ok("POST", "/api/sessions/"+itoa(id)+"/move", M{"pc_id": vpc})
	played(id, 30)
	// 30 мин по 60/ч + 30 мин по 120/ч
	e.eq("к оплате", e.ok("POST", "/api/sessions/"+itoa(id)+"/stop", nil)["due"], 90)
}

func TestMoveRules(t *testing.T) {
	e := newEnv(t)
	other := e.pcIn("PC2", 0)
	id := e.start(M{"minutes": 60})
	e.fails(400, "POST", "/api/sessions/"+itoa(id)+"/move", M{"pc_id": e.pc})
	e.ok("POST", "/api/sessions", M{"pc_id": other, "minutes": 30})
	e.fails(409, "POST", "/api/sessions/"+itoa(id)+"/move", M{"pc_id": other})
	// на ПК с той же ценой время не меняется
	third := e.pcIn("PC3", 0)
	r := e.ok("POST", "/api/sessions/"+itoa(id)+"/move", M{"pc_id": third})
	if r["old_left"] != r["new_left"] {
		t.Fatalf("время изменилось: %v → %v", r["old_left"], r["new_left"])
	}
}
