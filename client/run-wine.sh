#!/usr/bin/env bash
# Показать лаунчер в окне на Linux (Wine внутри Docker). Закрыть: закройте окно или нажмите Ctrl+C в терминале.
#   ./run-wine.sh [agent.json] [ширинаxвысота]
# Без аргументов берёт самый свежий agent*.json из папки загрузок. Сервер: $SERVER или localhost:8080.
set -e
cd "$(dirname "$0")"
downloads=$(xdg-user-dir DOWNLOAD 2>/dev/null || echo "$HOME/Downloads")
agent=${1:-$(ls -t "$downloads"/agent*.json 2>/dev/null | head -1)}
[ -f "$agent" ] || { echo "Нет agent.json. В панели: Зал → Компьютеры → Добавить → Скачать agent.json"; exit 1; }
[ -f out/ClubShell.exe ] || { echo "Сначала соберите лаунчер: client/build.sh"; exit 1; }
docker image inspect vexel-launcher >/dev/null 2>&1 || { echo "Первый запуск: готовлю Wine, несколько минут…"; docker build -t vexel-launcher -f Dockerfile.wine .; }

echo "Настройки: $agent"
echo "Окно появится через 10–20 секунд. Закрыть: закройте окно или Ctrl+C здесь."
# от имени пользователя: чужим экран не доступен
exec docker run --rm --init -i --name vexel-launcher --network host --ipc host \
  --user "$(id -u):$(id -g)" -e HOME=/tmp -e WINEPREFIX=/tmp/wp \
  -e DISPLAY="${DISPLAY:-:0}" -e SIZE="${2:-1600x900}" -e SERVER="${SERVER:-http://127.0.0.1:8080}" \
  -v /etc/localtime:/etc/localtime:ro -v /tmp/.X11-unix:/tmp/.X11-unix -v "$PWD/out":/app:ro -v "$(realpath "$agent")":/agent.json:ro \
  vexel-launcher bash -c '
    cp -r /wp /tmp/wp && cp -r /app /tmp/vexel && cd /tmp/vexel
    sed -E "s#(\"server_url\"[^:]*: *)\"[^\"]*\"#\1\"$SERVER\"#" /agent.json > agent.json
    # отдельный экран в окне: не зависит от видеокарты и оконного менеджера
    Xephyr :7 -screen "$SIZE" -title "Vexel" -no-host-grab >/dev/null 2>&1 & screen=$!
    sleep 1; export DISPLAY=:7
    openbox >/dev/null 2>&1 &
    wine ClubShell.exe >/dev/null 2>&1 &
    wait $screen'
