# Тестовый сервер на Windows (PowerShell): своя база в dev-data\, порт 8099.
# Запуск: powershell -ExecutionPolicy Bypass -File scripts\dev.ps1
# Демо-данные: в Git Bash выполнить  bash scripts/seed-demo.sh  (один раз, пока сервер работает).
Set-Location (Join-Path $PSScriptRoot "..")
New-Item -ItemType Directory -Force dev-data | Out-Null
$env:DB_DRIVER = "sqlite"; $env:DB_PATH = "dev-data/dev.db"; $env:PORT = "8099"
$env:ADMIN_USER = "root"; $env:ADMIN_PASS = "rootpass"
go build -o dev-data\vexel-dev.exe .
if ($LASTEXITCODE -ne 0) { exit 1 }
Write-Host "Панель: http://127.0.0.1:8099 (root / rootpass). Остановить: Ctrl+C"
.\dev-data\vexel-dev.exe
