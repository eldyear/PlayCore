#!/bin/bash
# Сборка Vexel TV одинаково на любом устройстве: нужен только Docker.
# Android SDK скачивается один раз в том Docker «vexel-android-sdk».
#   KEYSTORE=~/.vexel/vexel-tv.keystore bash tv/build-docker.sh [app|probe]
set -euo pipefail
cd "$(dirname "$0")"
WHAT=${1:-app}
KS=${KEYSTORE:-$HOME/.vexel/vexel-tv.keystore}
if [ ! -f "$KS" ]; then
  echo "Нет ключа подписи: $KS"
  echo "Возьмите его из архива секретов (scripts/secrets.sh unpack). Новый ключ создавать нельзя:"
  echo "уже установленное на ТВ приложение им не обновить."
  exit 1
fi
KSDIR=$(cd "$(dirname "$KS")" && pwd); KSNAME=$(basename "$KS")
docker run --rm --platform linux/amd64 -v vexel-android-sdk:/sdk -v "$PWD":/tv -v "$KSDIR":/ks:ro eclipse-temurin:17-jdk bash -c "
set -e
if [ ! -x /sdk/build-tools/34.0.0/aapt2 ]; then
  apt-get update -qq && apt-get install -y -qq unzip curl >/dev/null
  curl -fsL -o /tmp/t.zip https://dl.google.com/android/repository/commandlinetools-linux-11076708_latest.zip
  mkdir -p /sdk/cmdline-tools && unzip -q /tmp/t.zip -d /tmp/t && rm -rf /sdk/cmdline-tools/latest && mv /tmp/t/cmdline-tools /sdk/cmdline-tools/latest
  yes | /sdk/cmdline-tools/latest/bin/sdkmanager --sdk_root=/sdk --licenses >/dev/null
  /sdk/cmdline-tools/latest/bin/sdkmanager --sdk_root=/sdk 'platforms;android-34' 'build-tools;34.0.0' >/dev/null
fi
SDK=/sdk KEYSTORE=/ks/$KSNAME bash /tv/$WHAT/build.sh
chown -R $(id -u):$(id -g) /tv/$WHAT 2>/dev/null || true
"
