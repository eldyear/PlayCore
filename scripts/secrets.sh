#!/bin/bash
# Секреты, которых нет в git (репозиторий публичный!): ключ подписи Vexel TV, ключ обновлений, ключ adb, боевой .env.
#   bash scripts/secrets.sh pack     — собрать ~/vexel-secrets.tar.gz на этом устройстве
#   bash scripts/secrets.sh unpack ФАЙЛ — разложить на новом устройстве
# Переносите архив флешкой или через менеджер паролей. Не в git, не в чаты.
set -euo pipefail
cd "$(dirname "$0")/.."
V=$HOME/.vexel
case "${1:-}" in
pack)
  t=$(mktemp -d); trap 'rm -rf "$t"' EXIT
  cp "$V/vexel-tv.keystore" "$t/" 2>/dev/null || cp "$HOME/.cache/vexel-android-sdk/vexel-tv.keystore" "$t/"
  [ -f "$V/update-key.pem" ] && cp "$V/update-key.pem" "$t/"
  for k in "$HOME/.android/adbkey" "$HOME/.android/adbkey.pub"; do [ -f "$k" ] && cp "$k" "$t/"; done
  [ -f .env ] && cp .env "$t/prod.env"
  tar -czf "$HOME/vexel-secrets.tar.gz" -C "$t" . && chmod 600 "$HOME/vexel-secrets.tar.gz"
  echo "Готово: $HOME/vexel-secrets.tar.gz"; tar -tzf "$HOME/vexel-secrets.tar.gz" ;;
unpack)
  f=${2:?укажите архив}; t=$(mktemp -d); trap 'rm -rf "$t"' EXIT; tar -xzf "$f" -C "$t"
  mkdir -p "$V" "$HOME/.android"; chmod 700 "$V"
  cp "$t/vexel-tv.keystore" "$V/"
  [ -f "$t/update-key.pem" ] && { [ -f "$V/update-key.pem" ] || install -m 600 "$t/update-key.pem" "$V/"; }
  for k in adbkey adbkey.pub; do [ -f "$t/$k" ] && [ ! -f "$HOME/.android/$k" ] && cp "$t/$k" "$HOME/.android/"; done
  [ -f "$t/prod.env" ] && cp "$t/prod.env" "$V/prod.env"
  echo "Ключ подписи: $V/vexel-tv.keystore; adb: ~/.android/; боевой .env: $V/prod.env (нужен только на сервере клуба)" ;;
*) echo "bash scripts/secrets.sh pack | unpack ФАЙЛ"; exit 1 ;;
esac
