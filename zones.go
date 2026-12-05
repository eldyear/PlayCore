package main

import (
	"database/sql"
	"net/http"
	"strings"
)

// Зоны зала: «Основной», «VIP», «Bootcamp». У зоны своя цена часа, у тарифов — свои цены по зонам.
// Цена ПК: явный тариф → тариф, закреплённый за ПК → цена зоны → цена по умолчанию.
// В каждом случае цена тарифа может быть переопределена для зоны (tariff_prices).

type Zone struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	Color        string  `json:"color"`
	PricePerHour float64 `json:"price_per_hour"` // 0 — цена по умолчанию
	Sort         int64   `json:"sort"`
	PCs          int64   `json:"pcs"`
}

// createTable создаёт таблицу по описанию для SQLite, переводя типы для PostgreSQL.
func createTable(ddl string) {
	if db.driver == "postgres" {
		r := strings.NewReplacer("INTEGER PRIMARY KEY AUTOINCREMENT", "BIGSERIAL PRIMARY KEY", "INTEGER", "BIGINT", "REAL", "DOUBLE PRECISION", "BLOB", "BYTEA")
		ddl = r.Replace(ddl)
	}
	db.DB.Exec(ddl)
}

func migrateZones() {
	createTable(`CREATE TABLE IF NOT EXISTS zones (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		color TEXT NOT NULL DEFAULT '',
		price_per_hour REAL NOT NULL DEFAULT 0,
		sort INTEGER NOT NULL DEFAULT 0
	)`)
	createTable(`CREATE TABLE IF NOT EXISTS tariff_prices (
		tariff_id INTEGER NOT NULL,
		zone_id INTEGER NOT NULL,
		price REAL NOT NULL DEFAULT 0,
		PRIMARY KEY (tariff_id, zone_id)
	)`)
	ensureColumn("pcs", "zone_id", "INTEGER NOT NULL DEFAULT 0")

	// первый запуск: зоны из текстовых названий у ПК
	var n int64
	db.QueryRow("SELECT COUNT(*) FROM zones").Scan(&n)
	if n == 0 {
		rows, err := db.Query("SELECT DISTINCT zone FROM pcs WHERE zone <> '' ORDER BY zone")
		names := []string{}
		if err == nil {
			for rows.Next() {
				var z string
				if rows.Scan(&z) == nil {
					names = append(names, z)
				}
			}
			rows.Close()
		}
		if len(names) == 0 {
			names = []string{"Основной зал"}
		}
		for i, name := range names {
			insertID("INSERT INTO zones (name, sort) VALUES (?, ?)", name, i)
		}
	}
	// ПК без зоны (старые или созданные до миграции) — в зону с тем же названием, иначе в первую
	db.Exec("UPDATE pcs SET zone_id = COALESCE((SELECT z.id FROM zones z WHERE z.name = pcs.zone ORDER BY z.id LIMIT 1), 0) WHERE zone_id = 0")
	var first int64
	db.QueryRow("SELECT id FROM zones ORDER BY sort, id LIMIT 1").Scan(&first)
	db.Exec("UPDATE pcs SET zone_id = ?, zone = (SELECT name FROM zones WHERE id = ?) WHERE zone_id = 0 OR zone_id NOT IN (SELECT id FROM zones)", first, first)
}

func loadZones(q Q) ([]Zone, error) {
	rows, err := q.Query(`SELECT z.id, z.name, z.color, z.price_per_hour, z.sort, (SELECT COUNT(*) FROM pcs p WHERE p.zone_id = z.id)
		FROM zones z ORDER BY z.sort, z.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Zone{}
	for rows.Next() {
		var z Zone
		if err := rows.Scan(&z.ID, &z.Name, &z.Color, &z.PricePerHour, &z.Sort, &z.PCs); err != nil {
			return nil, err
		}
		list = append(list, z)
	}
	return list, rows.Err()
}

func loadZone(q Q, id int64) (Zone, bool) {
	var z Zone
	err := q.QueryRow("SELECT id, name, color, price_per_hour, sort FROM zones WHERE id = ?", id).Scan(&z.ID, &z.Name, &z.Color, &z.PricePerHour, &z.Sort)
	return z, err == nil
}

func pcZoneID(q Q, pcID int64) int64 {
	var id int64
	q.QueryRow("SELECT zone_id FROM pcs WHERE id = ?", pcID).Scan(&id)
	return id
}

// withZonePrice подставляет цену тарифа для зоны, если она задана.
func withZonePrice(q Q, t Tariff, zoneID int64) Tariff {
	if t.ID <= 0 || zoneID <= 0 {
		return t
	}
	var price float64
	if q.QueryRow("SELECT price FROM tariff_prices WHERE tariff_id = ? AND zone_id = ?", t.ID, zoneID).Scan(&price) != nil {
		return t
	}
	if t.Kind == TariffPackage {
		t.PackagePrice = price
	} else {
		t.PricePerHour, t.PricePerMinute = price, 0
	}
	return t
}

// zoneTariff — почасовая цена зоны как тариф (без id: в сеансе tariff_id = 0).
func zoneTariff(q Q, zoneID int64) (Tariff, bool) {
	z, ok := loadZone(q, zoneID)
	if !ok || z.PricePerHour <= 0 {
		return Tariff{}, false
	}
	return Tariff{Name: z.Name, Kind: TariffHourly, PricePerHour: z.PricePerHour, Active: true}, true
}

// tariffPrices — цены тарифов по зонам: tariff_id → zone_id → цена.
func tariffPrices(q Q) map[int64]map[int64]float64 {
	m := map[int64]map[int64]float64{}
	rows, err := q.Query("SELECT tariff_id, zone_id, price FROM tariff_prices")
	if err != nil {
		return m
	}
	defer rows.Close()
	for rows.Next() {
		var t, z int64
		var p float64
		if rows.Scan(&t, &z, &p) == nil {
			if m[t] == nil {
				m[t] = map[int64]float64{}
			}
			m[t][z] = p
		}
	}
	return m
}

// saveTariffPrices заменяет цены тарифа по зонам (пустая карта — убрать все).
func saveTariffPrices(q Q, tariffID int64, prices map[int64]float64) error {
	if err := run(q, "DELETE FROM tariff_prices WHERE tariff_id = ?", tariffID); err != nil {
		return err
	}
	for zoneID, price := range prices {
		if price < 0 {
			return fail(400, "Цена не может быть отрицательной")
		}
		if _, ok := loadZone(q, zoneID); !ok {
			continue
		}
		if err := run(q, "INSERT INTO tariff_prices (tariff_id, zone_id, price) VALUES (?,?,?)", tariffID, zoneID, price); err != nil {
			return err
		}
	}
	return nil
}

// --- API ---

func zonesListHandler(w http.ResponseWriter, r *http.Request) {
	list, err := loadZones(db)
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"zones": list})
}

type zoneReq struct {
	Name         string  `json:"name"`
	Color        string  `json:"color"`
	PricePerHour float64 `json:"price_per_hour"`
	Sort         int64   `json:"sort"`
}

func (z *zoneReq) check(id int64) error {
	z.Name = strings.TrimSpace(z.Name)
	if z.Name == "" {
		return fail(400, "Укажите название зоны")
	}
	if z.PricePerHour < 0 {
		return fail(400, "Цена не может быть отрицательной")
	}
	var other int64
	if db.QueryRow("SELECT id FROM zones WHERE LOWER(name) = LOWER(?) AND id <> ?", z.Name, id).Scan(&other) == nil {
		return fail(409, "Зона «"+z.Name+"» уже есть")
	}
	return nil
}

func zoneCreateHandler(w http.ResponseWriter, r *http.Request) {
	var req zoneReq
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if err := req.check(0); err != nil {
		writeAPIErr(w, err)
		return
	}
	id, err := insertID("INSERT INTO zones (name, color, price_per_hour, sort) VALUES (?,?,?,?)", req.Name, req.Color, req.PricePerHour, req.Sort)
	if err != nil {
		writeErr(w, 500, "Ошибка создания")
		return
	}
	logAction(r, "zone_create", "Зона «"+req.Name+"» · "+moneyStr(req.PricePerHour)+"/час")
	writeJSON(w, 200, map[string]interface{}{"id": id})
}

func zoneUpdateHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req zoneReq
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	if _, ok := loadZone(db, id); !ok {
		writeErr(w, 404, "Зона не найдена")
		return
	}
	if err := req.check(id); err != nil {
		writeAPIErr(w, err)
		return
	}
	err := withTx(func(q Q) error {
		if err := run(q, "UPDATE zones SET name = ?, color = ?, price_per_hour = ?, sort = ? WHERE id = ?", req.Name, req.Color, req.PricePerHour, req.Sort, id); err != nil {
			return err
		}
		// текстовое название у ПК — для лаунчера и старых отчётов
		return run(q, "UPDATE pcs SET zone = ? WHERE zone_id = ?", req.Name, id)
	})
	if err != nil {
		writeAPIErr(w, err)
		return
	}
	logAction(r, "zone_update", "Зона «"+req.Name+"» · "+moneyStr(req.PricePerHour)+"/час")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func zoneDeleteHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	z, ok := loadZone(db, id)
	if !ok {
		writeErr(w, 404, "Зона не найдена")
		return
	}
	var pcs int64
	db.QueryRow("SELECT COUNT(*) FROM pcs WHERE zone_id = ?", id).Scan(&pcs)
	if pcs > 0 {
		writeErr(w, 400, "В зоне есть компьютеры ("+itoa(pcs)+"). Сначала перенесите их в другую зону.")
		return
	}
	db.Exec("DELETE FROM tariff_prices WHERE zone_id = ?", id)
	db.Exec("DELETE FROM zones WHERE id = ?", id)
	logAction(r, "zone_delete", "Зона «"+z.Name+"» удалена")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// resolveZone — зона для ПК из запроса: по id, иначе по названию (создаётся), иначе первая.
func resolveZone(q Q, zoneID int64, name string) (Zone, error) {
	if zoneID > 0 {
		if z, ok := loadZone(q, zoneID); ok {
			return z, nil
		}
		return Zone{}, fail(400, "Зона не найдена")
	}
	name = strings.TrimSpace(name)
	var z Zone
	err := q.QueryRow("SELECT id, name, color, price_per_hour, sort FROM zones WHERE "+
		map[bool]string{true: "LOWER(name) = LOWER(?)", false: "? = ''"}[name != ""]+" ORDER BY sort, id LIMIT 1", name).
		Scan(&z.ID, &z.Name, &z.Color, &z.PricePerHour, &z.Sort)
	if err == nil {
		return z, nil
	}
	if err != sql.ErrNoRows {
		return z, err
	}
	if name == "" {
		name = "Основной зал"
	}
	id, err := q.Insert("INSERT INTO zones (name, sort) VALUES (?, 99)", name)
	return Zone{ID: id, Name: name, Sort: 99}, err
}
