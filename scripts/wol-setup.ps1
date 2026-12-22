# Настройка Windows для включения ПК по сети (Wake-on-LAN). Запустить ОДИН раз на каждом ПК от администратора:
#   powershell -ExecutionPolicy Bypass -File wol-setup.ps1
# Что делает:
#   1. выключает «быстрый запуск» Windows: с ним ПК после «Завершения работы» не выключается до конца,
#      и сетевая карта часто не ждёт сигнала включения (быстрый запуск подозревается и в пропадании интернета);
#   2. у проводной сетевой карты включает пробуждение по «волшебному пакету» и отключает энергосбережение
#      (Energy Efficient Ethernet / Green Ethernet), которое может мешать и пробуждению, и связи;
#   3. показывает MAC-адрес (лаунчер 1.2.2 сам передаёт его в панель).
# Чего скрипт сделать не может: включить Wake-on-LAN в BIOS. Это нужно сделать вручную (см. в конце).
# Ничего не удаляет. Перезагрузите ПК после запуска.

$ErrorActionPreference = 'Continue'
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Host 'Запустите от имени администратора (правой кнопкой -> «Запуск от имени администратора»).' -ForegroundColor Red
    exit 1
}

Write-Host '1. Быстрый запуск Windows' -ForegroundColor Cyan
Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power' -Name HiberbootEnabled -Value 0 -Type DWord
Write-Host '   выключен'

Write-Host '2. Сетевые карты' -ForegroundColor Cyan
# ключи драйверов одинаковы на любом языке Windows; значения: 1 — включить, 0 — выключить
$want = [ordered]@{
    '*WakeOnMagicPacket' = '1'   # пробуждение по волшебному пакету (стандартный ключ)
    'S5WakeOnLan'        = '1'   # Realtek: пробуждение из выключенного состояния
    'EnablePME'          = '1'   # Intel: разрешить пробуждение
    '*EEE'               = '0'   # Energy Efficient Ethernet
    'EEELinkAdvertisement' = '0' # Intel: EEE
    'AdvancedEEE'        = '0'   # Realtek: Advanced EEE
    'EnableGreenEthernet' = '0'  # Realtek: Green Ethernet
    'PowerSavingMode'    = '0'   # Realtek: энергосбережение
    'ReduceSpeedOnPowerDown' = '0' # Intel: понижать скорость при выключении
}
$nics = Get-NetAdapter -Physical | Where-Object { $_.MediaType -eq '802.3' }
if (-not $nics) { Write-Host '   проводная сетевая карта не найдена (по Wi-Fi включить ПК нельзя)' -ForegroundColor Yellow }
foreach ($n in $nics) {
    Write-Host ("   {0} ({1}), MAC {2}" -f $n.Name, $n.InterfaceDescription, ($n.MacAddress -replace '-', ':'))
    foreach ($k in $want.Keys) {
        $p = Get-NetAdapterAdvancedProperty -Name $n.Name -AllProperties -RegistryKeyword $k -ErrorAction SilentlyContinue
        if (-not $p) { continue }
        if ("$($p.RegistryValue)" -eq $want[$k]) { Write-Host "     $k уже $($want[$k])"; continue }
        try {
            Set-NetAdapterAdvancedProperty -Name $n.Name -RegistryKeyword $k -RegistryValue $want[$k] -NoRestart -ErrorAction Stop
            Write-Host "     $k -> $($want[$k])" -ForegroundColor Green
        } catch { Write-Host "     $k не изменён: $_" -ForegroundColor Yellow }
    }
    try {
        Set-NetAdapterPowerManagement -Name $n.Name -WakeOnMagicPacket Enabled -NoRestart -ErrorAction Stop
        Write-Host '     пробуждение по волшебному пакету: включено' -ForegroundColor Green
    } catch { Write-Host "     управление питанием: $_" -ForegroundColor Yellow }
    # «Разрешить этому устройству выводить компьютер из ждущего режима»
    powercfg /deviceenablewake "$($n.InterfaceDescription)" 2>$null | Out-Null
}
# применяем настройки карт (связь пропадёт на несколько секунд)
$nics | Restart-NetAdapter -ErrorAction SilentlyContinue

Write-Host ''
Write-Host 'Готово. Осталось в BIOS (при включении ПК — Del или F2):' -ForegroundColor Cyan
Write-Host '  - включить Wake on LAN / Power On By PCI-E / Resume By LAN (название зависит от платы);'
Write-Host '  - выключить ErP / EuP Ready / Deep Sleep — иначе карта обесточена после выключения.'
Write-Host 'Проверка: выключите ПК через «Пуск -> Завершение работы» и нажмите в панели «Включить по сети».'
Write-Host 'Индикатор на сетевом разъёме выключенного ПК должен гореть — это значит, карта ждёт сигнала.'
