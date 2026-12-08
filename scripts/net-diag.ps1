# Диагностика пропадания интернета на ПК клуба. Только читает, ничего не меняет.
# Запускать, когда интернет пропал, ДО перезагрузки (от администратора):
#   powershell -ExecutionPolicy Bypass -File net-diag.ps1
# Результат: C:\Users\Public\Documents\vexel-net-<ПК>-<дата>.txt — прислать файл целиком.

$ErrorActionPreference = 'Continue'
$out = Join-Path ([Environment]::GetFolderPath('CommonDocuments')) ("vexel-net-{0}-{1}.txt" -f $env:COMPUTERNAME, (Get-Date -Format 'yyyyMMdd-HHmm'))

function Section($title, [scriptblock]$body) {
    "`r`n===== $title =====" | Out-File $out -Append -Encoding utf8
    try { & $body 2>&1 | Out-String -Width 220 | Out-File $out -Append -Encoding utf8 }
    catch { "ошибка: $_" | Out-File $out -Append -Encoding utf8 }
}

"Vexel net-diag  $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss')  $env:COMPUTERNAME" | Out-File $out -Encoding utf8

# Как был включён ПК: 0x0 — полная загрузка, 0x1 — «быстрый запуск» (гибридная), 0x2 — из гибернации.
Section 'Тип последних загрузок (Kernel-Boot 27)' {
    Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-Boot'; Id = 27 } -MaxEvents 8 |
        Select-Object TimeCreated, Message
}
Section 'Быстрый запуск (HiberbootEnabled) и режимы питания' {
    Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power' -Name HiberbootEnabled -ErrorAction SilentlyContinue |
        Select-Object HiberbootEnabled
    powercfg /a
}
Section 'Время работы' { (Get-Date) - (Get-CimInstance Win32_OperatingSystem).LastBootUpTime }

Section 'Сетевые адаптеры' {
    Get-NetAdapter | Select-Object Name, InterfaceDescription, Status, LinkSpeed, MacAddress, DriverVersion, DriverDate
}
Section 'Энергосбережение адаптеров' { Get-NetAdapterPowerManagement | Format-List Name, AllowComputerToTurnOffDevice, DeviceSleepOnDisconnect, SelectiveSuspend, WakeOnMagicPacket }
Section 'Дополнительные свойства адаптеров (EEE, Green Ethernet, offload…)' {
    Get-NetAdapterAdvancedProperty | Select-Object Name, DisplayName, DisplayValue
}
# Фильтры трафика (cFosSpeed, Killer, NetLimiter, VPN, античиты) — частая причина конфликтов
Section 'Включённые привязки и фильтры адаптеров' {
    Get-NetAdapterBinding -AllBindings -ErrorAction SilentlyContinue | Where-Object Enabled |
        Select-Object Name, DisplayName, ComponentID
}

Section 'ipconfig /all' { ipconfig /all }
Section 'Профиль сети и подключение (NCSI)' { Get-NetConnectionProfile }
Section 'Маршруты IPv4' { route print -4 }
Section 'ARP' { arp -a }

Section 'Проверка связи' {
    $gw = (Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue | Sort-Object RouteMetric | Select-Object -First 1).NextHop
    "шлюз: $gw"
    foreach ($h in @($gw, '1.1.1.1', '8.8.8.8')) {
        if ($h) { "ping $h"; Test-Connection $h -Count 3 -ErrorAction SilentlyContinue | Select-Object Address, ResponseTime, StatusCode }
    }
    'DNS ya.ru:'; Resolve-DnsName ya.ru -ErrorAction SilentlyContinue | Select-Object Name, IPAddress
    'DNS через 8.8.8.8:'; Resolve-DnsName ya.ru -Server 8.8.8.8 -ErrorAction SilentlyContinue | Select-Object Name, IPAddress
    'TCP 443 до faceit.com:'; Test-NetConnection faceit.com -Port 443 -WarningAction SilentlyContinue | Select-Object RemoteAddress, TcpTestSucceeded
}

Section 'FACEIT: службы и драйверы' {
    Get-Service | Where-Object { $_.Name -match 'faceit' -or $_.DisplayName -match 'faceit' } | Select-Object Name, Status, StartType
    Get-CimInstance Win32_SystemDriver | Where-Object { $_.Name -match 'faceit|cfos|killer|netlimiter|wfp|vpn|tap|wintun' } |
        Select-Object Name, State, StartMode, PathName
}

# Ошибки и предупреждения сети за 12 часов: конфликт IP (Tcpip 4199), DHCP, разрывы линка драйвера сетевой карты
Section 'События сети за 12 часов' {
    $nic = (Get-NetAdapter | Select-Object -ExpandProperty DriverName -ErrorAction SilentlyContinue) -replace '.*\\', '' -replace '\.sys$', ''
    Get-WinEvent -FilterHashtable @{ LogName = 'System'; StartTime = (Get-Date).AddHours(-12) } -ErrorAction SilentlyContinue |
        Where-Object { $_.ProviderName -match 'Tcpip|Dhcp|NDIS|NetBT|DNS|^e1|^e2|^rt|Realtek|Intel|Killer|WLAN|NetAdapter' -or $nic -contains $_.ProviderName -or $_.Level -le 2 } |
        Select-Object -First 200 TimeCreated, Id, LevelDisplayName, ProviderName, Message
}
Section 'NCSI (проверка интернета Windows) за 12 часов' {
    Get-WinEvent -LogName 'Microsoft-Windows-NCSI/Operational' -MaxEvents 60 -ErrorAction SilentlyContinue |
        Where-Object TimeCreated -gt (Get-Date).AddHours(-12) | Select-Object TimeCreated, Id, Message
}

"`r`nГотово: $out"
Write-Host "Готово. Файл: $out"
