#!/bin/bash
# Тестовый сервер на этом устройстве: своя база в dev-data/, демо-данные, порт 8099.
# Боевую базу не трогает. Работает на Linux, macOS и Windows (Git Bash).
#   bash scripts/dev.sh          — запустить (при первом запуске создаст демо-данные)
#   bash scripts/dev.sh reset    — стереть тестовую базу и начать заново
set -euo pipefail
cd "$(dirname "$0")/.."
PORT=${DEV_PORT:-8099}
[ "${1:-}" = reset ] && rm -rf dev-data
fresh=0; [ -f dev-data/dev.db ] || fresh=1
mkdir -p dev-data
ROOT=$(pwd -W 2>/dev/null || pwd)   # pwd -W — путь в виде C:/... в Git Bash на Windows
export DB_DRIVER=sqlite DB_PATH="$ROOT/dev-data/dev.db" PORT ADMIN_USER=root ADMIN_PASS=rootpass
go build -o dev-data/vexel-dev . || exit 1
./dev-data/vexel-dev > dev-data/server.log 2>&1 &
PID=$!
trap 'kill $PID 2>/dev/null' EXIT INT TERM
for _ in $(seq 1 50); do curl -fs "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1 && break; sleep 0.2; done
if [ $fresh = 1 ]; then bash scripts/seed-demo.sh "http://127.0.0.1:$PORT"; fi
IP=$( { ipconfig getifaddr en0 2>/dev/null || ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' || true; } | awk '{print $1; exit}')
echo "Панель:   http://127.0.0.1:$PORT   (root / rootpass)"
[ -z "$IP" ] || echo "В сети:   http://$IP:$PORT   — этот адрес вводить в лаунчере и на ТВ при тестах"
echo "Лог:      dev-data/server.log.  Остановить: Ctrl+C"
wait $PID
