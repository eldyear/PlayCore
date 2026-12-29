package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

// PCWindows — итог настройки Windows на ПК (служба лаунчера проверяет и исправляет «быстрый запуск»,
// энергосбережение сетевой карты и т. п.; см. client/Club.Core/WindowsTuning.cs). Хранится в pcs.win_state как JSON.
type PCWindows struct {
	CheckedAt int64    `json:"checked_at"`
	Off       bool     `json:"off"`     // настройку выключили при установке — только проверка
	Changed   []string `json:"changed"` // что Vexel исправил при последней проверке
	Issues    []string `json:"issues"`  // что нужно сделать человеку
	Reboot    bool     `json:"reboot"`  // настройки сетевой карты применятся после перезагрузки
	IP        string   `json:"ip"`
	DHCP      bool     `json:"dhcp"` // адрес от роутера (false — задан вручную)
}

func parseWindows(raw string) *PCWindows {
	if raw == "" {
		return nil
	}
	var w PCWindows
	if json.Unmarshal([]byte(raw), &w) != nil {
		return nil
	}
	return &w
}

// sameIPIssues: два ПК с одним адресом мешают друг другу — интернет пропадает то у одного, то у другого.
func sameIPIssues(list []PC) {
	byIP := map[string][]int{}
	for i := range list {
		if w := list[i].Windows; w != nil && w.IP != "" {
			byIP[w.IP] = append(byIP[w.IP], i)
		}
	}
	for ip, idx := range byIP {
		if len(idx) < 2 {
			continue
		}
		for _, i := range idx {
			others := []string{}
			for _, j := range idx {
				if j != i {
					others = append(others, list[j].Name)
				}
			}
			sort.Strings(others)
			list[i].Windows.Issues = append(list[i].Windows.Issues,
				"IP-адрес "+ip+" такой же, как у "+strings.Join(others, ", ")+": интернет будет пропадать то у одного, то у другого. Задайте ПК разные адреса.")
		}
	}
}

// pcWindowsTuneHandler — переключатель «Настраивать Windows» у ПК: {"tune": true|false}.
// Служба-сторож узнаёт его вместе с проверкой обновлений (agentUpdateHandler, поле win_tune) в течение минуты.
func pcWindowsTuneHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeErr(w, 400, "Некорректный id")
		return
	}
	var req struct {
		Tune *bool `json:"tune"`
	}
	if err := jsonDecode(r, &req); err != nil || req.Tune == nil {
		writeErr(w, 400, "Некорректный запрос")
		return
	}
	var name string
	if db.QueryRow("SELECT name FROM pcs WHERE id = ?", id).Scan(&name) != nil {
		writeErr(w, 404, "ПК не найден")
		return
	}
	mode := "off"
	if *req.Tune {
		mode = "on"
	}
	if _, err := db.Exec("UPDATE pcs SET win_tune = ? WHERE id = ?", mode, id); err != nil {
		writeErr(w, 500, "Ошибка БД")
		return
	}
	if *req.Tune {
		logAction(r, "pc_windows_tune", "«"+name+"»: Vexel настраивает Windows")
	} else {
		logAction(r, "pc_windows_tune", "«"+name+"»: Vexel только проверяет Windows")
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
