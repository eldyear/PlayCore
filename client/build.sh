#!/usr/bin/env bash
# Сборка C#-клиента (WPF + служба) под Windows из Linux.
# Результат: client/out/ClubShell.exe + ClubAgent.Service.exe (self-contained).
set -e
cd "$(dirname "$0")"
VERSION=$(tr -d '[:space:]' < ../VERSION)

# старая папка могла остаться от другой сборки: настройки и ярлыки сохраняем, остальное собираем начисто
[ ! -d out ] || find out -mindepth 1 -maxdepth 1 ! -name agent.json ! -name games -exec rm -rf {} +

opts="-c Release -r win-x64 --self-contained true -p:Version=$VERSION -o out"
publish="dotnet publish ClubShell/ClubShell.csproj $opts && dotnet publish ClubAgent.Service/ClubAgent.Service.csproj $opts"

# есть .NET SDK 8 — собираем им, иначе через Docker
if dotnet --list-sdks 2>/dev/null | grep -q '^8\.'; then
  sh -c "$publish"
else
  cache=$HOME/.cache/vexel-nuget
  mkdir -p "$cache"
  # NuGet под чужим uid не работает (именованный мьютекс), поэтому собираем от root и возвращаем файлы себе
  docker run --rm -e NUGET_PACKAGES=/nuget -v "$cache":/nuget -v "$PWD":/app -w /app mcr.microsoft.com/dotnet/sdk:8.0 \
    sh -c "$publish; code=\$?; chown -R $(id -u):$(id -g) /app /nuget; exit \$code"
fi

for f in ClubShell.exe ClubAgent.Service.exe; do
  [ -f "out/$f" ] || { echo "ОШИБКА: в сборке нет $f"; exit 1; }
done
echo ""
echo "Готово: client/out/ $VERSION ($(du -sh out | cut -f1))"
echo "  - ClubShell.exe           (оболочка/лаунчер)"
echo "  - ClubAgent.Service.exe   (служба-сторож)"
echo ""
echo "Первая установка: release/VexelSetup-$VERSION.exe (bash scripts/release.sh setup)"
echo "Дальше — обновления из панели: bash scripts/release.sh"
