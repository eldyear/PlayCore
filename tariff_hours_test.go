package main

import (
	"testing"
	"time"
)

func TestPackageHours(t *testing.T) {
	at := func(h, m int) int64 { return time.Date(2026, 12, 20, h, m, 0, 0, time.Local).Unix() }
	night := Tariff{Name: "Ночь", Kind: TariffPackage, DurationMinutes: 600, SellFrom: 22 * 60, SellTo: 8 * 60, SellUntil: true}
	for _, c := range []struct {
		now, from, want int64 // want 0 — не продаётся
	}{
		{at(21, 59), 0, 0}, {at(22, 0), 0, 600}, {at(0, 0), 0, 480}, {at(7, 30), 0, 30}, {at(8, 0), 0, 0},
		{at(23, 0), at(23, 0) + 3600, 480}, // продление: время пойдёт с полуночи
		{at(7, 0), at(8, 30), 0},           // оплаченное и так длится дольше
	} {
		got, err := sellNow(night, c.now, c.from)
		if (err != nil) != (c.want == 0) || (err == nil && got.DurationMinutes != c.want) {
			t.Errorf("%s: %d, %v; нужно %d", time.Unix(c.now, 0).Format("15:04"), got.DurationMinutes, err, c.want)
		}
	}
	night.SellUntil = false
	if got, err := sellNow(night, at(0, 0), 0); err != nil || got.DurationMinutes != 600 {
		t.Error("без обрезки должно быть 10 часов", got.DurationMinutes, err)
	}
	night.SellFrom, night.SellTo = 0, 0
	if _, err := sellNow(night, at(12, 0), 0); err != nil {
		t.Error("без часов продаётся всегда", err)
	}
}

func TestPackageHoursInAPI(t *testing.T) {
	e := newEnv(t)
	n := time.Now()
	m := int64(n.Hour()*60 + n.Minute())
	body := M{"name": "Не сейчас", "kind": "package", "duration_minutes": 60, "package_price": 50, "active": true,
		"sell_from": (m + 120) % 1440, "sell_to": (m + 180) % 1440}
	id := e.ok("POST", "/api/tariffs", body)["id"]
	e.fails(400, "POST", "/api/sessions", M{"pc_id": e.pc, "tariff_id": id, "method": "cash"})
	body["sell_from"], body["sell_to"] = (m+1440-60)%1440, (m+60)%1440
	e.ok("PUT", "/api/tariffs/"+itoa(int64(id.(float64))), body)
	e.eq("в свои часы", e.quote(M{"tariff_id": id})["amount"], 50)
	e.start(M{"tariff_id": id, "method": "cash"})
}

func TestCodeOnlyForClients(t *testing.T) {
	e := newEnv(t)
	e.ok("POST", "/api/promos", M{"kind": "code", "code": "ACC", "discount_percent": 20, "active": true, "clients_only": true})
	e.fails(400, "POST", "/api/sessions/quote", M{"pc_id": e.pc, "minutes": 60, "promo_code": "acc"})
	c := e.client("Бек", 0)
	e.eq("клиенту", e.quote(M{"client_id": c, "minutes": 60, "promo_code": "acc"})["amount"], 48)
}
