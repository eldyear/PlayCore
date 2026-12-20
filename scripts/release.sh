#!/bin/bash
# Подписанные пакеты обновлений для панели: Настройки → Обновления → «Загрузить пакет».
#   bash scripts/release.sh            — лаунчер и сервер (Linux, Docker)
#   bash scripts/release.sh launcher   — только лаунчер
#   bash scripts/release.sh setup      — VexelSetup.exe, установщик лаунчера (собирается и вместе с лаунчером)
#   bash scripts/release.sh server     — только сервер
#   bash scripts/release.sh windows    — сервер для Windows: VexelServerSetup.exe и пакет обновления
# Версия — в файле VERSION, перед выпуском её нужно увеличить: старую версию поверх новой ПК и сервер не поставят.
# Нужен ключ ~/.vexel/update-key.pem (scripts/secrets.sh). Пакеты появятся в release/, в git они не попадают.
set -euo pipefail
cd "$(dirname "$0")/.."
V=$(tr -d '[:space:]' < VERSION)
what=${1:-all}
case "$what" in all|launcher|setup|server|windows) ;; *) sed -n '2,9p' "$0"; exit 1 ;; esac
mkdir -p release
pack() { go run ./tools/vxpack pack "$1" "$V" "$2" "release/vexel-$1-$V.vxu"; }
if [ "$what" = all ] || [ "$what" = server ]; then
  t=$(mktemp -d); trap 'rm -rf "$t"' EXIT
  arch=${SERVER_ARCH:-amd64}
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$t/easylock" .
  pack "server-linux-$arch" "$t/easylock"
fi
if [ "$what" = windows ]; then
  bash build-windows.sh
  pack server-windows-amd64 easylock.exe
  docker build -q -t vexel-nsis client/installer >/dev/null
  docker run --rm -u "$(id -u):$(id -g)" -v "$PWD/server-installer":/w:ro -v "$PWD/client/installer":/assets:ro -v "$PWD/easylock.exe":/src/easylock.exe:ro \
    -v "$PWD/release":/out -w /w vexel-nsis makensis -V2 -INPUTCHARSET UTF8 "-DVERSION=$V" server.nsi
  echo "release/VexelServerSetup-$V.exe  ($(du -h "release/VexelServerSetup-$V.exe" | cut -f1))"
fi
setup() {
  # список файлов установки и удаления: удаляем только своё, папка могла быть не только под Vexel
  python3 - client/out client/installer/files.nsh <<'PY'
import os, sys
root, out = sys.argv[1:]
win = lambda p: p.replace('/', '\\')
inst, rem, dirs = [], [], []
for d, sub, files in os.walk(root):
    sub.sort()
    rel = os.path.relpath(d, root)
    rel = '' if rel == '.' else rel
    if rel == '': sub[:] = [x for x in sub if x not in ('games', 'covers', '.update')]
    files = sorted(f for f in files if not f.endswith(('.pdb', '.log')) and f != 'agent.json')
    at = win('$INSTDIR/' + rel).rstrip('\\')
    if files: inst.append(f'  SetOutPath "{at}"')
    for f in files:
        inst.append('  File "/src/%s"' % os.path.join(rel, f))
        rem.append(f'  Delete "{at}\\{f}"')
    if rel: dirs.append(f'  RMDir "{at}"')
open(out, 'w').write('!macro VexelFiles\n%s\n!macroend\n!macro VexelRemove\n%s\n!macroend\n' % ('\n'.join(inst), '\n'.join(rem + dirs[::-1])))
PY
  docker build -q -t vexel-nsis client/installer >/dev/null
  docker run --rm -u "$(id -u):$(id -g)" -v "$PWD/client/installer":/w:ro -v "$PWD/client/out":/src:ro -v "$PWD/release":/out -w /w \
    vexel-nsis makensis -V2 -INPUTCHARSET UTF8 "-DVERSION=$V" vexel.nsi
  echo "release/VexelSetup-$V.exe  ($(du -h "release/VexelSetup-$V.exe" | cut -f1))"
}
if [ "$what" = all ] || [ "$what" = launcher ] || [ "$what" = setup ]; then
  bash client/build.sh
  [ "$what" = setup ] || pack launcher client/out
  setup
fi
