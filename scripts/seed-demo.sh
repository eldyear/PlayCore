#!/bin/bash
# Демо-данные для тестового сервера: зоны, 6 ПК, 2 консоли, клиент, открытая смена.
set -euo pipefail
B=${1:-http://127.0.0.1:8099}
J=$(mktemp); trap 'rm -f "$J"' EXIT
post() { curl -fs -b "$J" -c "$J" -H 'Content-Type: application/json' -d "$2" "$B$1"; }
id() { sed -n 's/.*"id":\([0-9]*\).*/\1/p' | head -1; }
post /api/login '{"username":"root","password":"rootpass"}' >/dev/null
post /api/shifts/open '{"opening_balance":1000}' >/dev/null || true
VIP=$(post /api/zones '{"name":"VIP","color":"#ff7030","price_per_hour":120,"sort":2}' | id)
PS=$(post /api/zones '{"name":"Консоли","color":"#40c8be","price_per_hour":150,"sort":3}' | id)
for n in 1 2 3 4; do post /api/pcs "{\"name\":\"PC-0$n\"}" >/dev/null; done
for n in 5 6; do post /api/pcs "{\"name\":\"PC-0$n\",\"zone_id\":$VIP}" >/dev/null; done
for n in 1 2; do post /api/pcs "{\"name\":\"PS-$n\",\"kind\":\"console\",\"zone_id\":$PS}" >/dev/null; done
post /api/clients '{"name":"Тест Клиент","phone":"+996700000000","balance":500,"password":"test1234"}' >/dev/null
echo "Демо-данные: 6 ПК, 2 консоли, клиент «Тест Клиент» (пароль test1234), смена открыта"
