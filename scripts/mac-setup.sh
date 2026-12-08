#!/bin/bash
# Подготовка MacBook для работы с Vexel: сервер, панель, лаунчер, Vexel TV.
# Запуск из корня репозитория: bash scripts/mac-setup.sh [путь/к/vexel-transfer.tar.gz]
set -euo pipefail
cd "$(dirname "$0")/.."

command -v brew >/dev/null || { echo "Нужен Homebrew: https://brew.sh"; exit 1; }
brew install go openjdk@17 node android-platform-tools
brew install --cask docker || true   # Docker Desktop — для боевого запуска через docker compose
brew install --cask dotnet-sdk || true   # для тестов лаунчера (собирать .exe удобнее на Windows/Linux)

JAVA_HOME=$(brew --prefix openjdk@17)/libexec/openjdk.jdk/Contents/Home
export JAVA_HOME PATH="$JAVA_HOME/bin:$PATH"

# Android SDK для сборки Vexel TV (без Android Studio)
SDK=${SDK:-$HOME/Library/Android/sdk}
if [ ! -x "$SDK/build-tools/34.0.0/aapt2" ]; then
  mkdir -p "$SDK/cmdline-tools"
  tmp=$(mktemp -d)
  curl -fL -o "$tmp/tools.zip" https://dl.google.com/android/repository/commandlinetools-mac-11076708_latest.zip
  unzip -q "$tmp/tools.zip" -d "$tmp" && rm -rf "$SDK/cmdline-tools/latest" && mv "$tmp/cmdline-tools" "$SDK/cmdline-tools/latest"
  yes | "$SDK/cmdline-tools/latest/bin/sdkmanager" --sdk_root="$SDK" --licenses >/dev/null
  "$SDK/cmdline-tools/latest/bin/sdkmanager" --sdk_root="$SDK" "platforms;android-34" "build-tools;34.0.0"
fi

# Файлы, которых нет в git: база, .env, ключ подписи, ключ adb, история разговора с Claude
if [ -n "${1:-}" ]; then
  t=$(mktemp -d); tar -xzf "$1" -C "$t"
  [ -d "$t/data" ] && { [ -d data ] && mv data "data.bak.$(date +%s)"; cp -R "$t/data" data; }
  [ -f "$t/.env" ] && cp -n "$t/.env" .env
  mkdir -p "$HOME/.vexel" && cp "$t/vexel-tv.keystore" "$HOME/.vexel/" 2>/dev/null || true
  mkdir -p "$HOME/.android" && cp -n "$t/adbkey" "$t/adbkey.pub" "$HOME/.android/" 2>/dev/null || true
  if [ -d "$t/claude" ]; then
    key=$(pwd | sed 's#[^A-Za-z0-9]#-#g')
    mkdir -p "$HOME/.claude/projects/$key/memory"
    cp "$t"/claude/*.jsonl "$HOME/.claude/projects/$key/" 2>/dev/null || true
    cp -n "$t"/claude/memory/* "$HOME/.claude/projects/$key/memory/" 2>/dev/null || true
  fi
  echo "Перенесено: data/, .env, ~/.vexel/vexel-tv.keystore, ~/.android/adbkey, история Claude"
fi

go test ./... && echo "Сервер: тесты проходят"
echo
echo "Готово. Дальше:"
echo "  сервер:     docker compose up -d --build        (или: go run .)"
echo "  CSS:        sh web/build-css.sh"
echo "  Vexel TV:   SDK=$SDK KEYSTORE=\$HOME/.vexel/vexel-tv.keystore bash tv/app/build.sh"
echo "  телевизор:  adb connect IP_ТВ:5555"
echo "  Claude:     claude --resume   (выбрать прошлый разговор)"
