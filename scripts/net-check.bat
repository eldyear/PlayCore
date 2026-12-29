@echo off
rem Vexel: why does the internet drop on this PC. Double-click; it asks for administrator rights itself.
rem The batch part is ASCII only; the PowerShell code follows the #PSSTART# line below.
setlocal
set "VNC_BAT=%~f0"
net session >nul 2>&1
if not errorlevel 1 goto run
powershell -NoProfile -Command "Start-Process -FilePath $env:VNC_BAT -Verb RunAs"
exit /b
:run
title Vexel - internet check
powershell -NoProfile -ExecutionPolicy Bypass -Command "$c = ((Get-Content -LiteralPath $env:VNC_BAT -Raw -Encoding UTF8) -split '(?m)^#PSSTART#\s*$', 2)[1]; & ([scriptblock]::Create($c)) -Mode menu"
echo.
pause
exit /b

#PSSTART#
# Проверка пропадания интернета на ПК клуба. Режимы:
#   menu  — меню (по умолчанию, из .bat);
#   watch — фоновое наблюдение (запускается задачей планировщика VexelNetWatch от SYSTEM).
# Разбор только читает журналы и настройки. Меняет что-то только пункт 4 «Исправить» и пункты 2/3 (задача наблюдения).
param([string]$Mode = 'menu')
$ErrorActionPreference = 'SilentlyContinue'
$ProgressPreference = 'SilentlyContinue'

$Dir = Join-Path $env:ProgramData 'VexelNet'
$WatchLog = Join-Path $Dir 'watch.log'
$TaskName = 'VexelNetWatch'
$U8 = New-Object Text.UTF8Encoding($false)
$null = New-Item -ItemType Directory -Force -Path $Dir

# ---------- мелочи ----------
function T($d) { $d.ToString('dd.MM HH:mm') }
function Dur([TimeSpan]$s) {
    if ($s.TotalMinutes -lt 1) { return ('{0} с' -f [int]$s.TotalSeconds) }
    if ($s.TotalHours -lt 1) { return ('{0} мин' -f [int][math]::Floor($s.TotalMinutes)) }
    if ($s.TotalDays -lt 1) { return ('{0} ч {1} мин' -f [int][math]::Floor($s.TotalHours), $s.Minutes) }
    return ('{0} дн {1} ч' -f [int][math]::Floor($s.TotalDays), $s.Hours)
}
function Short($m) {
    if (-not $m) { return '' }
    $l = ($m -split "`r?`n")[0].Trim()
    if ($l.Length -gt 140) { $l = $l.Substring(0, 140) + '…' }
    $l
}
function PingOk($h, $timeout = 1000) {
    if (-not $h) { return $false }
    try { return ((New-Object Net.NetworkInformation.Ping).Send($h, $timeout).Status -eq 'Success') } catch { return $false }
}
function Get-Gateway {
    $r = Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' | Where-Object { $_.NextHop -ne '0.0.0.0' } |
        Sort-Object RouteMetric | Select-Object -First 1
    if ($r) { $r.NextHop }
}
function Get-DnsServer {
    (Get-DnsClientServerAddress -AddressFamily IPv4 | Where-Object { $_.ServerAddresses } | Select-Object -First 1).ServerAddresses | Select-Object -First 1
}
function Get-Wired { Get-NetAdapter -Physical | Where-Object { $_.MediaType -eq '802.3' -and $_.InterfaceDescription -notmatch 'Bluetooth' } }
function Get-Boots($since) {
    Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-Boot'; Id = 27; StartTime = $since } |
        ForEach-Object { [pscustomobject]@{ Time = $_.TimeCreated; Type = [int]$_.Properties[0].Value } } | Sort-Object Time
}
function BootName($t) {
    switch ($t) { 0 { 'полный запуск' } 1 { '«быстрый запуск»' } 2 { 'выход из гибернации' } default { "тип $t" } }
}
function Clean($s) { "$s" -replace '[;\t\r\n]', ',' }

# ---------- фоновое наблюдение ----------
function WL($kind, $text) {
    [IO.File]::AppendAllText($WatchLog, ("{0}`t{1}`t{2}`r`n" -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $kind, $text), $U8)
}
function Get-Snapshot($gw, $gwEverOk) {
    $w = @(Get-Wired)
    $up = @($w | Where-Object Status -eq 'Up')
    $gwOk = (PingOk $gw 1000) -or (PingOk $gw 1000)
    $ip = $null
    if ($up) { $ip = (Get-NetIPAddress -AddressFamily IPv4 -InterfaceIndex $up[0].ifIndex | Select-Object -First 1).IPAddress }
    $cls = if (-not $w) { 'nowired' } elseif (-not $up) { 'cable' } elseif (-not $ip -or $ip -like '169.254.*') { 'dhcp' }
           elseif (-not $gwOk -and $gwEverOk) { 'lan' } elseif (-not $gwOk) { 'nogwping' } else { 'upstream' }
    $nic = if ($w) { $w[0] } else { $null }
    'class={0};status={1};speed={2};ip={3};gw={4};gwok={5};nic={6}' -f $cls, (Clean (($w | ForEach-Object Status) -join ',')),
        (Clean $nic.LinkSpeed), $ip, $gw, $gwOk, (Clean $nic.InterfaceDescription)
}
function Run-Watch {
    $mtx = New-Object Threading.Mutex($false, 'Global\VexelNetWatch')
    if (-not $mtx.WaitOne(0)) { return }
    if ((Test-Path $WatchLog) -and (Get-Item $WatchLog).Length -gt 2MB) {
        [IO.File]::WriteAllLines($WatchLog, [string[]](Get-Content $WatchLog -Encoding UTF8 | Select-Object -Last 5000), $U8)
    }
    $last = Get-Content $WatchLog -Encoding UTF8 -Tail 3 | Where-Object { $_ -match "`t(DOWN|UP|NOUP|START)`t" } | Select-Object -Last 1
    if ($last -match "`tDOWN`t") { WL 'NOUP' 'обрыв не закончился до выключения или перезагрузки' }
    $boot = Get-Boots (Get-Date).AddDays(-3) | Select-Object -Last 1
    WL 'START' ("boot={0}" -f $boot.Type)

    $gw = Get-Gateway; $gwAt = Get-Date; $gwEverOk = $false
    $fail = 0; $down = $null
    $hourAt = Get-Date; $n = 0; $gwLost = 0; $netLost = 0
    $dnsAt = Get-Date; $dnsFail = 0
    while ($true) {
        if (((Get-Date) - $gwAt).TotalSeconds -ge 30) { $g = Get-Gateway; if ($g) { $gw = $g }; $gwAt = Get-Date }
        $gwOk = PingOk $gw 1000
        if ($gwOk) { $gwEverOk = $true }
        $netOk = (PingOk '1.1.1.1' 1000) -or (PingOk '8.8.8.8' 1000)
        $n++
        if (-not $gwOk) { $gwLost++ }
        if (-not $netOk) { $netLost++ }
        if ($netOk) {
            if ($down) { WL 'UP' ('sec={0}' -f [int]((Get-Date) - $down).TotalSeconds); $down = $null }
            $fail = 0
        } else {
            $fail++
            if ($fail -eq 3 -and -not $down) { $down = (Get-Date).AddSeconds(-6); WL 'DOWN' (Get-Snapshot $gw $gwEverOk) }
        }
        if ($netOk -and ((Get-Date) - $dnsAt).TotalSeconds -ge 60) {
            $dnsAt = Get-Date
            $srv = Get-DnsServer
            $ok = $false
            try { $ok = [bool](Resolve-DnsName 'faceit.com' -Server $srv -DnsOnly -QuickTimeout -ErrorAction Stop) } catch { }
            if (-not $ok) { $dnsFail++; if ($dnsFail -eq 2) { WL 'DNS' ('server={0}' -f $srv) } }
            else { if ($dnsFail -ge 2) { WL 'DNSUP' '' }; $dnsFail = 0 }
        }
        if (((Get-Date) - $hourAt).TotalMinutes -ge 60) {
            WL 'HOUR' ('n={0};gw={1};net={2};gwever={3}' -f $n, $gwLost, $netLost, $gwEverOk)
            $hourAt = Get-Date; $n = 0; $gwLost = 0; $netLost = 0
        }
        Start-Sleep -Seconds 2
    }
}
function Read-WatchLog($since) {
    if (-not (Test-Path $WatchLog)) { return @() }
    Get-Content $WatchLog -Encoding UTF8 | ForEach-Object {
        $p = $_ -split "`t", 3
        if ($p.Count -lt 2) { return }
        $t = [datetime]::MinValue
        if (-not [datetime]::TryParseExact($p[0], 'yyyy-MM-dd HH:mm:ss', $null, 'None', [ref]$t)) { return }
        if ($t -lt $since) { return }
        $d = @{}
        if ($p.Count -gt 2) { foreach ($kv in ($p[2] -split ';')) { $i = $kv.IndexOf('='); if ($i -gt 0) { $d[$kv.Substring(0, $i)] = $kv.Substring($i + 1) } } }
        [pscustomobject]@{ Time = $t; Kind = $p[1]; Data = $d; Raw = $(if ($p.Count -gt 2) { $p[2] } else { '' }) }
    }
}
function Watch-Installed { [bool](Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue) }
function Start-WatchTask {
    $ps1 = Join-Path $Dir 'net-check.ps1'
    $code = ((Get-Content -LiteralPath $env:VNC_BAT -Raw -Encoding UTF8) -split '(?m)^#PSSTART#\s*$', 2)[1]
    # с BOM: Windows PowerShell 5.1 без BOM прочитал бы русский текст неверно
    [IO.File]::WriteAllText($ps1, $code, (New-Object Text.UTF8Encoding($true)))
    $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument ('-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File "{0}" -Mode watch' -f $ps1)
    $trigger = New-ScheduledTaskTrigger -AtStartup
    $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -ExecutionTimeLimit ([TimeSpan]::Zero)
    Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force -ErrorAction Stop | Out-Null
    Start-ScheduledTask -TaskName $TaskName
}
function Stop-WatchTask {
    Stop-ScheduledTask -TaskName $TaskName
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
}

# ---------- разбор ----------
$script:R = New-Object System.Collections.Generic.List[string]
function Say($text = '', $color = 'Gray') { Write-Host $text -ForegroundColor $color; $script:R.Add($text) }
$script:F = New-Object System.Collections.ArrayList
# W: 3 — найден сам обрыв или прямая причина; 2 — настройка, которая может рвать связь; 1 — на заметку
function Find($w, $title, $why, $fix) { [void]$script:F.Add([pscustomobject]@{ W = $w; Title = $title; Why = $why; Fix = $fix }) }

$KindText = @{
    card     = 'сетевая карта сообщила о потере связи (кабель / коммутатор)'
    reset    = 'Windows перезапускала зависшую сетевую карту'
    net      = 'Windows отключилась от сети'
    dhcp     = 'ПК не смог получить или продлить IP-адрес у роутера'
    conflict = 'другое устройство в сети заняло IP-адрес этого ПК'
    inet     = 'Windows видела сеть, но не видела интернет'
}
$ClassText = @{
    cable    = 'сетевая карта показывала «кабель не подключён»'
    nowired  = 'проводная сетевая карта пропала из системы'
    dhcp     = 'кабель подключён, но у ПК не было IP-адреса'
    lan      = 'кабель подключён, адрес есть, но роутер не отвечал'
    nogwping = 'кабель подключён, но интернета нет (роутер на ping не отвечает, точнее не сказать)'
    upstream = 'роутер отвечал, а дальше интернета не было'
}

function Run-Analysis {
    $days = 3
    $a = Read-Host 'За сколько последних дней смотреть журналы? (Enter — 3)'
    if ($a -match '^\d+$' -and [int]$a -gt 0) { $days = [int]$a }
    $since = (Get-Date).AddDays(-$days)
    Write-Host ''
    Write-Host 'Собираю данные, около минуты…' -ForegroundColor Cyan

    $os = Get-CimInstance Win32_OperatingSystem
    $uptime = (Get-Date) - $os.LastBootUpTime

    # --- включения, выключения, сон ---
    $boots = @(Get-Boots $since.AddDays(-2))
    $shut = @(Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-General'; Id = 13; StartTime = $since } | ForEach-Object TimeCreated)
    $sleeps = @(Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-Power'; Id = 42; StartTime = $since } | ForEach-Object TimeCreated)
    $wakes = @(Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Power-Troubleshooter'; Id = 1; StartTime = $since } | ForEach-Object TimeCreated)
    $crash = @(Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-Power'; Id = 41; StartTime = $since } | ForEach-Object TimeCreated)
    # перезапуск карты пунктом 4 — не обрыв
    $fixes = @(Read-WatchLog $since | Where-Object Kind -eq 'FIX' | ForEach-Object Time)
    $starts = @($boots | ForEach-Object Time) + $wakes + $fixes
    $stops = $shut + $sleeps
    function IsNoise($t) {
        foreach ($b in $starts) { $d = ($t - $b).TotalSeconds; if ($d -ge -5 -and $d -le 180) { return $true } }
        foreach ($s in $stops) { $d = ($s - $t).TotalSeconds; if ($d -ge -5 -and $d -le 120) { return $true } }
        return $false
    }
    function SessionOf($t) {
        $b = $boots | Where-Object { $_.Time -le $t } | Select-Object -Last 1
        $w = $wakes | Where-Object { $_ -le $t -and (-not $b -or $_ -gt $b.Time) } | Select-Object -Last 1
        [pscustomobject]@{ Boot = $b; Wake = $w }
    }

    # --- следы обрывов в журналах ---
    $nicSvc = @(Get-CimInstance Win32_NetworkAdapter -Filter 'PhysicalAdapter=TRUE' | ForEach-Object ServiceName | Where-Object { $_ })
    $sysWarn = @(Get-WinEvent -FilterHashtable @{ LogName = 'System'; StartTime = $since; Level = 1, 2, 3 })
    $signals = New-Object System.Collections.ArrayList
    $dnsTimes = New-Object System.Collections.ArrayList
    foreach ($e in $sysWarn) {
        $p = $e.ProviderName; $k = $null
        if ($nicSvc -contains $p) { $k = 'card' }
        elseif ($p -match 'NDIS') { $k = 'reset' }
        elseif ($p -match 'Tcpip' -and $e.Id -eq 4199) { $k = 'conflict' }
        elseif ($p -match 'Dhcp-Client') { $k = 'dhcp' }
        elseif ($p -match 'DNS-Client' -and $e.Id -eq 1014) { [void]$dnsTimes.Add($e.TimeCreated); continue }
        if ($k -and -not (IsNoise $e.TimeCreated)) { [void]$signals.Add([pscustomobject]@{ Time = $e.TimeCreated; Kind = $k; Text = (Short $e.Message) }) }
    }
    Get-WinEvent -FilterHashtable @{ LogName = 'Microsoft-Windows-NetworkProfile/Operational'; Id = 10001; StartTime = $since } | ForEach-Object {
        if (-not (IsNoise $_.TimeCreated)) { [void]$signals.Add([pscustomobject]@{ Time = $_.TimeCreated; Kind = 'net'; Text = (Short $_.Message) }) }
    }
    # NCSI: переход IPv4 из «Internet» в «Local»/«None»
    $prev = $null
    Get-WinEvent -FilterHashtable @{ LogName = 'Microsoft-Windows-NCSI/Operational'; Id = 4042; StartTime = $since } | Sort-Object TimeCreated | ForEach-Object {
        if ($_.Message -match 'V4' -and $_.Message -match 'Capability:\s*(\w+)') {
            $cap = $Matches[1]
            if ($prev -eq 'Internet' -and $cap -ne 'Internet' -and -not (IsNoise $_.TimeCreated)) {
                [void]$signals.Add([pscustomobject]@{ Time = $_.TimeCreated; Kind = 'inet'; Text = "Internet -> $cap" })
            }
            $prev = $cap
        }
    }
    # склеиваем сигналы в обрывы (между сигналами одного обрыва — не больше 10 минут)
    $episodes = New-Object System.Collections.ArrayList
    $cur = $null
    foreach ($s in ($signals | Sort-Object Time)) {
        if ($cur -and ($s.Time - $cur.Last).TotalMinutes -le 10) { [void]$cur.Items.Add($s); $cur.Last = $s.Time }
        else { $cur = [pscustomobject]@{ Start = $s.Time; Last = $s.Time; Items = (New-Object System.Collections.ArrayList) }; [void]$cur.Items.Add($s); [void]$episodes.Add($cur) }
    }

    # --- журнал наблюдения ---
    $wl = @(Read-WatchLog $since)
    $wDown = New-Object System.Collections.ArrayList
    $bootOfWatch = $null
    for ($i = 0; $i -lt $wl.Count; $i++) {
        $x = $wl[$i]
        if ($x.Kind -eq 'START') { $bootOfWatch = $x.Data['boot'] }
        if ($x.Kind -ne 'DOWN') { continue }
        $end = $null; $byReboot = $false
        for ($j = $i + 1; $j -lt $wl.Count; $j++) {
            if ($wl[$j].Kind -eq 'UP') { $end = [int]$wl[$j].Data['sec']; break }
            if ($wl[$j].Kind -in 'NOUP', 'START') { $byReboot = $true; break }
        }
        [void]$wDown.Add([pscustomobject]@{ Time = $x.Time; Class = $x.Data['class']; Sec = $end; Reboot = $byReboot; Boot = $bootOfWatch; Raw = $x.Raw })
    }
    $wDns = @($wl | Where-Object Kind -eq 'DNS')
    $wHours = @($wl | Where-Object Kind -eq 'HOUR')

    # --- настройки и состояние сейчас ---
    $hb = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power' -Name HiberbootEnabled).HiberbootEnabled
    $hiberFile = Test-Path "$env:SystemDrive\hiberfil.sys"
    $fastOn = ($hb -eq 1) -and $hiberFile
    $wired = @(Get-Wired)
    $wifiUp = @(Get-NetAdapter -Physical | Where-Object { $_.MediaType -ne '802.3' -and $_.Status -eq 'Up' })
    $virtUp = @(Get-NetAdapter | Where-Object { $_.Status -eq 'Up' -and $_.Virtual -and $_.InterfaceDescription -notmatch 'Hyper-V|Loopback' })
    $defRoutes = @(Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' | Where-Object { $_.NextHop -ne '0.0.0.0' })
    $gw = Get-Gateway
    $dnsSrv = Get-DnsServer
    $aspm = $null
    $q = (powercfg /query SCHEME_CURRENT SUB_PCIEXPRESS ASPM) -join "`n"
    if ($q -match ':\s*0x([0-9a-fA-F]{8})') { $aspm = [Convert]::ToInt32($Matches[1], 16) }
    $energyKeys = @('*EEE', 'EEELinkAdvertisement', 'AdvancedEEE', 'EnableGreenEthernet', 'PowerSavingMode', 'ReduceSpeedOnPowerDown', 'GigaLite', 'AutoPowerSaveModeEnabled', 'SavePowerNowEnabled', 'ULPMode')
    $suspectRe = '(?i)\b(cfos|killer|rivet|netlimiter|radmin|hamachi|zerotier|openvpn|wireguard|softether|npcap|winpcap|nordvpn|protonvpn|windscribe|adguard|glasswire|exitlag|wtfast|noping|warp|kaspersky|eset|avast|avg|outline|psiphon)\b'
    $suspects = @(Get-CimInstance Win32_Service | Where-Object { $_.State -eq 'Running' -and ("$($_.Name) $($_.DisplayName)" -match $suspectRe) } | ForEach-Object DisplayName) +
                @(Get-CimInstance Win32_SystemDriver | Where-Object { $_.State -eq 'Running' -and ("$($_.Name) $($_.DisplayName)" -match $suspectRe) } | ForEach-Object DisplayName) |
                Sort-Object -Unique
    $faceit = [bool](Get-Service | Where-Object { $_.Name -match 'faceit' -or $_.DisplayName -match 'faceit' })

    Write-Host 'Проверяю связь сейчас (до роутера и в интернет)…' -ForegroundColor Cyan
    function Ms($v) { if ($v -gt 0) { "$v мс" } else { '—' } }
    function LossTest($h, $count = 20) {
        $ok = 0; $times = New-Object System.Collections.ArrayList
        $pg = New-Object Net.NetworkInformation.Ping
        for ($i = 0; $i -lt $count; $i++) {
            try { $r = $pg.Send($h, 1000); if ($r.Status -eq 'Success') { $ok++; [void]$times.Add([int]$r.RoundtripTime) } } catch { }
            Start-Sleep -Milliseconds 250
        }
        $m = $times | Measure-Object -Maximum -Average
        [pscustomobject]@{ Host = $h; Lost = $count - $ok; N = $count; Avg = [int]$m.Average; Max = [int]$m.Maximum }
    }
    $ltGw = if ($gw) { LossTest $gw } else { $null }
    $ltNet = LossTest '1.1.1.1'
    $dnsOk = $false; try { $dnsOk = [bool](Resolve-DnsName 'faceit.com' -Server $dnsSrv -DnsOnly -QuickTimeout -ErrorAction Stop) } catch { }
    $tcpOk = $false
    try { $tc = New-Object Net.Sockets.TcpClient; $tcpOk = $tc.ConnectAsync('faceit.com', 443).Wait(4000) -and $tc.Connected; $tc.Close() } catch { }

    # ================= выводы =================
    $wakeNote = { param($t) $s = SessionOf $t; $txt = ''
        if ($s.Boot) { $txt = 'ПК был включён: ' + (BootName $s.Boot.Type) + ', за ' + (Dur ($t - $s.Boot.Time)) + ' до этого' }
        if ($s.Wake) { $txt += '; до этого выходил из сна (' + (T $s.Wake) + ')' }
        $txt }

    # 1. что поймало наблюдение
    if ($wDown.Count) {
        $groups = $wDown | Group-Object Class | Sort-Object Count -Descending
        $top = $groups[0].Name
        $list = ($wDown | ForEach-Object {
            $how = if ($_.Sec -ne $null) { 'вернулся сам через ' + (Dur ([TimeSpan]::FromSeconds($_.Sec))) } elseif ($_.Reboot) { 'вернулся только после перезагрузки/выключения' } else { 'ещё не вернулся' }
            '   ' + (T $_.Time) + ' — ' + $ClassText[$_.Class] + '; ' + $how + $(if ($_.Boot -eq '1') { '; ПК был включён «быстрым запуском»' } else { '' })
        }) -join "`n"
        $rebootOnly = @($wDown | Where-Object Reboot).Count
        switch ($top) {
            'cable' {
                Find 3 'Обрывается сам кабель: сетевая карта теряет связь с коммутатором' (
                    "Наблюдение поймало обрывы:`n$list`n" +
                    'В эти моменты Windows видела сетевой кабель как выдернутый. Значит, дело не в интернете и не в роутере: рвётся связь между ПК и коммутатором. ' +
                    'Обычно виноват кабель или разъём (переломы, плохо обжат, перегнут под столом), порт коммутатора или энергосбережение сетевой карты.') (
                    'Поменяйте местами кабель и порт коммутатора с соседним ПК, где всё работает. Обрывы переехали с кабелем — менять кабель; с портом — коммутатор; остались на этом ПК — сетевая карта или её настройки (пункт 4 меню).')
            }
            'lan' {
                Find 3 'Кабель подключён, но ПК перестаёт «достучаться» до роутера' (
                    "Наблюдение поймало обрывы:`n$list`n" +
                    'Кабель в эти моменты был подключён и адрес был, но роутер не отвечал. Если в это же время на других ПК интернет был — зависает сетевая карта или её драйвер на этом ПК. ' +
                    $(if ($rebootOnly) { "$rebootOnly раз связь вернулась только после перезагрузки — это типичная картина зависшего драйвера сетевой карты. " } else { '' }) +
                    'Если же в этот момент пропадало у всех — виноват коммутатор или роутер. Если адрес ПК задан вручную — ещё одна частая причина: этот адрес занял другой телефон или ПК (см. ниже).') (
                    'Выключите «быстрый запуск» и энергосбережение карты (пункт 4 меню), обновите драйвер сетевой карты с сайта производителя материнской платы. В следующий раз при обрыве попробуйте отключить и включить адаптер в «Сетевых подключениях»: помогло — точно карта/драйвер.')
            }
            'upstream' {
                Find 3 'ПК тут ни при чём: роутер отвечает, а дальше интернета нет' (
                    "Наблюдение поймало обрывы:`n$list`n" +
                    'Связь от ПК до роутера в эти моменты работала. Интернет пропадал дальше — в роутере или у провайдера. Скорее всего, в эти же минуты интернет пропадал и на других ПК.') (
                    'Сверьте время обрывов с другими ПК и с журналом роутера. Перезагрузите роутер, проверьте его нагрузку и прошивку, при повторении — звоните провайдеру с этими временами.')
            }
            'dhcp' {
                Find 3 'ПК теряет IP-адрес: роутер не выдаёт или не продлевает адрес' (
                    "Наблюдение поймало обрывы:`n$list`n" +
                    'Кабель был подключён, но адреса у ПК не было. Роутер не ответил на запрос адреса: переполнен список адресов (DHCP), роутер завис, или связь рвалась на мгновение.') (
                    'В роутере закрепите за каждым ПК свой адрес (резервирование DHCP) и проверьте, хватает ли адресов в пуле.')
            }
            default {
                Find 3 'Наблюдение поймало обрывы' ("$list") 'Пришлите отчёт — разберём подробнее.'
            }
        }
    }
    if ($wDns.Count) {
        Find 3 'Иногда не работает DNS (определение адресов сайтов)' (
            'Наблюдение ' + $wDns.Count + ' раз видело: интернет есть, но DNS-сервер ' + $wDns[0].Data['server'] + ' не отвечает. Для игрока это выглядит как «нет интернета», хотя пинг идёт.') (
            'Укажите в роутере (или в настройках сетевой карты) DNS-серверы 1.1.1.1 и 8.8.8.8.')
    }
    if ($wHours.Count) {
        $sn = ($wHours | ForEach-Object { [int]$_.Data['n'] } | Measure-Object -Sum).Sum
        $sg = ($wHours | Where-Object { $_.Data['gwever'] -eq 'True' } | ForEach-Object { [int]$_.Data['gw'] } | Measure-Object -Sum).Sum
        $sl = ($wHours | ForEach-Object { [int]$_.Data['net'] } | Measure-Object -Sum).Sum
        if ($sn -gt 0 -and ($sl / $sn) -gt 0.01) {
            $where = if ($sg / $sn -gt 0.01) { 'теряются даже пакеты до роутера — значит, проблема на участке ПК → кабель → коммутатор → роутер' } else { 'до роутера пакеты доходят — потери за роутером (роутер или провайдер)' }
            Find 2 'Кратковременные потери связи' ('За время наблюдения потеряно ' + [math]::Round(100 * $sl / $sn, 1) + "% проверок интернета; $where. Короткие провалы рвут игру на FACEIT, хотя браузер их не замечает.") ''
        }
    }

    # 2. что нашлось в журналах Windows
    if ($episodes.Count) {
        $kinds = @($episodes | ForEach-Object { $_.Items } | ForEach-Object Kind | Sort-Object -Unique)
        $list = ($episodes | Select-Object -Last 12 | ForEach-Object {
            $ks = ($_.Items | ForEach-Object Kind | Sort-Object -Unique | ForEach-Object { $KindText[$_] }) -join '; '
            '   ' + (T $_.Start) + ' — ' + $ks + "`n      " + (& $wakeNote $_.Start)
        }) -join "`n"
        $fastEp = @($episodes | Where-Object { $s = SessionOf $_.Start; $s.Boot -and $s.Boot.Type -eq 1 }).Count
        $fastTxt = if ($fastEp) { " Обрывов, когда ПК был включён «быстрым запуском»: $fastEp из $($episodes.Count) (про быстрый запуск — ниже)." } else { '' }
        if ($kinds -contains 'conflict') {
            Find 3 'Конфликт IP-адресов: другое устройство заняло адрес этого ПК' (
                "Windows записала конфликт адресов. Когда два устройства в сети получают один адрес, связь у них по очереди пропадает.`n$list") (
                'В роутере закрепите за каждым ПК свой адрес (резервирование DHCP). Если на ПК адреса прописаны вручную — проверьте, что они не повторяются и не входят в диапазон, который раздаёт роутер.')
        }
        if ($kinds -contains 'card' -or $kinds -contains 'reset') {
            Find 3 'Сетевая карта теряла связь или зависала' (
                "В журнале Windows есть записи драйвера сетевой карты в моменты обрыва:`n$list`n" +
                'Это значит, что рвалась связь на участке «ПК — кабель — коммутатор» или зависала сама карта, а не интернет у провайдера.' + $fastTxt) (
                'Сначала пункт 4 меню (выключить быстрый запуск и энергосбережение карты). Если не помогло — поменять кабель и порт коммутатора с соседним ПК и посмотреть, переедет ли проблема; обновить драйвер сетевой карты.')
        } elseif ($kinds -contains 'net' -or $kinds -contains 'dhcp') {
            Find 3 'Windows теряла подключение к сети' (
                "Найдены моменты, когда Windows отключалась от сети:`n$list`n" +
                'Драйвер карты при этом ничего не написал — это бывает и при обрыве кабеля, и при сбое получения адреса у роутера.' + $fastTxt) (
                'Пункт 4 меню; проверить кабель и порт коммутатора; в роутере закрепить за ПК адрес. Для точного ответа включите наблюдение (пункт 2).')
        } elseif ($kinds -contains 'inet') {
            Find 2 'Windows замечала «нет интернета» при подключённой сети' (
                "Моменты, когда сеть была, а интернета Windows не видела:`n$list`n" +
                'По журналам не понять, кто виноват: роутер/провайдер или зависшая карта. Если в эти моменты у других ПК интернет был — дело в этом ПК.' + $fastTxt) (
                'Включите наблюдение (пункт 2) — оно покажет точно, на каком участке пропадает связь.')
        }
    }
    if ($dnsTimes.Count -ge 20) {
        Find 2 'Много ошибок DNS' ("Windows $($dnsTimes.Count) раз не дождалась ответа DNS-сервера ($dnsSrv). Игра в такие моменты не может найти серверы.") 'Укажите DNS 1.1.1.1 и 8.8.8.8 в роутере или в настройках сетевой карты.'
    }
    if ($crash.Count) {
        Find 1 'ПК выключался аварийно' ('Аварийные выключения (без «Завершения работы»): ' + (($crash | ForEach-Object { T $_ }) -join ', ') + '. Если это выдёргивание из розетки при пропавшем интернете — понятно; если нет — проверить питание.') ''
    }

    # 3. настройки, которые могут рвать связь
    $recentBoots = @($boots | Where-Object { $_.Time -ge $since })
    $fastBoots = @($recentBoots | Where-Object Type -eq 1).Count
    if ($fastOn) {
        Find $(if ($fastBoots) { 3 } else { 2 }) 'Включён «быстрый запуск» Windows — главный подозреваемый, раз помогает перезагрузка' (
            '«Завершение работы» при быстром запуске на самом деле не выключает Windows: ядро и драйверы засыпают, как при гибернации, и при включении просыпаются в прежнем состоянии. ' +
            'Сетевая карта днями не перезапускается начисто, и сбой в её драйвере копится. А «Перезагрузка» всегда делает полный запуск — поэтому после неё интернет работает. ' +
            'Это совпадает с жалобой: «помогает перезагрузка, а если перезагрузить сразу после включения — работает весь день».' +
            $(if ($recentBoots.Count) { " За $days дн. ПК включали $($recentBoots.Count) раз, из них «быстрым запуском» — $fastBoots." } else { '' })) (
            'Пункт 4 меню выключит быстрый запуск (то же делает wol-setup.ps1).')
    }
    foreach ($n in $wired) {
        $pm = Get-NetAdapterPowerManagement -Name $n.Name -ErrorAction SilentlyContinue
        if ("$($pm.AllowComputerToTurnOffDevice)" -eq 'Enabled') {
            Find 2 "Windows разрешено отключать сетевую карту для экономии энергии ($($n.Name))" 'Галочка «Разрешить отключение этого устройства для экономии энергии»: Windows может усыпить карту, и после этого она иногда не просыпается до перезагрузки.' 'Пункт 4 меню снимет эту галочку.'
        }
        $on = @()
        foreach ($k in $energyKeys) {
            $p = Get-NetAdapterAdvancedProperty -Name $n.Name -AllProperties -RegistryKeyword $k -ErrorAction SilentlyContinue
            if ($p -and "$($p.RegistryValue)" -ne '0' -and "$($p.RegistryValue)" -ne '') { $on += $(if ($p.DisplayName) { $p.DisplayName } else { $k }) }
        }
        if ($on) {
            Find 2 "Включено энергосбережение сетевой карты ($($n.Name))" ('Включено: ' + ($on -join ', ') + '. Карта «дремлет», когда трафика мало, и с частью коммутаторов связь от этого на секунды рвётся — в игре это обрыв.') 'Пункт 4 меню выключит.'
        }
        if ($n.Status -eq 'Up') {
            $bps = [double]$n.ReceiveLinkSpeed; if (-not $bps) { $bps = [double]$n.Speed }
            $sd = Get-NetAdapterAdvancedProperty -Name $n.Name -AllProperties -RegistryKeyword '*SpeedDuplex' -ErrorAction SilentlyContinue
            $can1g = ($sd -and ($sd.ValidRegistryValues -contains '6')) -or ($n.InterfaceDescription -match 'Gigabit|GbE|2\.5G|GBE')
            if ($bps -gt 0 -and $bps -lt 1e9 -and $can1g) {
                $forced = $sd -and "$($sd.RegistryValue)" -ne '0'
                Find 2 "Сетевая карта работает на $($n.LinkSpeed) вместо 1 Гбит/с" $(if ($forced) { 'Скорость карты выставлена вручную в её настройках.' } else { 'Карта умеет 1 Гбит/с, но договорилась только на 100 Мбит/с. Обычно это признак повреждённого кабеля или разъёма (из 4 пар жил работают только 2) или старого порта коммутатора. Такой кабель часто и рвёт связь.' }) $(if ($forced) { 'Верните «Скорость и дуплекс» в «Автосогласование».' } else { 'Замените кабель или переобжмите разъёмы; проверьте, гигабитный ли коммутатор.' })
            }
            if (-not $n.FullDuplex) { Find 2 'Сетевая карта в режиме полудуплекса' 'Обычно это из-за плохого кабеля или ручной настройки скорости — пакеты теряются.' 'Проверьте кабель, верните «Скорость и дуплекс» в «Автосогласование».' }
            $st = Get-NetAdapterStatistics -Name $n.Name -ErrorAction SilentlyContinue
            $err = [int64]$st.ReceivedPacketErrors + [int64]$st.OutboundPacketErrors
            if ($err -gt 100) { Find 2 "Сетевая карта видит битые пакеты ($err с момента включения)" 'Битые пакеты — признак плохого кабеля, разъёма или помех рядом с кабелем (силовые провода, удлинители).' 'Замените кабель, проложите его отдельно от силовых проводов.' }
        }
        $ipif = Get-NetIPInterface -InterfaceIndex $n.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue
        $myIp = (Get-NetIPAddress -InterfaceIndex $n.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue | Select-Object -First 1).IPAddress
        if ($ipif -and "$($ipif.Dhcp)" -eq 'Disabled' -and $myIp) {
            $last = [int]($myIp -split '\.')[-1]
            Find 2 "IP-адрес задан вручную: $myIp" (
                'Если этот адрес входит в диапазон, который роутер раздаёт сам (DHCP), роутер рано или поздно выдаст его телефону, приставке или другому ПК. ' +
                'Тогда у двух устройств один адрес, и интернет у этого ПК пропадает «сам по себе», а кабель при этом подключён. После перезагрузки ПК снова забирает адрес себе, и всё работает до следующего раза.' +
                $(if ($last -ge 100 -and $last -le 199) { " Адрес .$last попадает в диапазон 100–199, который многие роутеры (TP-Link и др.) раздают по умолчанию." } else { '' })) (
                "Откройте роутер ($gw) → DHCP и посмотрите диапазон адресов. Либо выдайте ПК клуба адреса вне его (например, .10–.30), либо включите на ПК получение адреса автоматически и закрепите адрес за MAC-адресом в роутере (резервирование).")
        }
        if ("$($n.DriverProvider)" -match 'Microsoft' -and $n.InterfaceDescription -match 'Realtek') {
            Find 2 'Стоит стандартный драйвер Windows, а не драйвер Realtek' (
                "Драйвер $($n.DriverVersion) от $($n.DriverDate) поставила сама Windows. В нём нет настроек энергосбережения, хотя в самой карте оно может работать, и известны зависания связи.") (
                'Скачайте с realtek.com драйвер «PCIe GbE Family Controller» для Windows 10/11 (или с сайта материнской платы), установите, перезагрузите и снова запустите пункт 4: появятся настройки энергосбережения, и он их выключит.')
        }
        if ($n.DriverDate) {
            $dd = $null; try { $dd = [datetime]$n.DriverDate } catch { }
            if ($dd -and ((Get-Date) - $dd).TotalDays -gt 3 * 365) { Find 1 "Драйвер сетевой карты старый ($($n.DriverDate))" 'В старых драйверах встречаются ошибки с зависанием карты, особенно после быстрого запуска и сна.' 'Скачайте свежий драйвер с сайта производителя материнской платы или карты (Realtek, Intel).' }
        }
    }
    if ($aspm -ne $null -and $aspm -ne 0) {
        Find 2 'Включена экономия энергии линии PCI Express' 'Windows понижает питание шины, на которой сидит сетевая карта. На части плат после этого карта «отваливается» до перезагрузки.' 'Пункт 4 меню выключит её в текущей схеме питания.'
    }
    if ($wifiUp.Count -and $wired.Count) { Find 1 'Одновременно подключены кабель и Wi-Fi' ('Подключено: ' + (($wifiUp | ForEach-Object Name) -join ', ') + '. Windows может переключать трафик между ними, и игра теряет соединение.') 'Отключите Wi-Fi на игровом ПК.' }
    if ($virtUp.Count) { Find 1 'Есть виртуальные сетевые адаптеры (VPN и т. п.)' ('Подключены: ' + (($virtUp | ForEach-Object InterfaceDescription) -join '; ') + '. Такие программы (Radmin VPN, Hamachi, ZeroTier, VPN) могут перехватывать трафик.') 'Если они не нужны клубу — удалите.' }
    if ($defRoutes.Count -gt 1) { Find 1 'Несколько путей в интернет' ('Маршрутов по умолчанию: ' + $defRoutes.Count + ' (' + (($defRoutes | ForEach-Object { "$($_.InterfaceAlias) → $($_.NextHop)" }) -join '; ') + ').') 'Оставьте один — через проводную карту.' }
    if ($suspects) { Find $(if ($faceit) { 2 } else { 1 }) 'Программы, которые вмешиваются в сетевой трафик' ('Запущены: ' + ($suspects -join '; ') + '.' + $(if ($faceit) { ' Античит FACEIT плохо уживается с частью таких фильтров и VPN.' } else { '' })) 'Если не нужны — удалите и понаблюдайте.' }

    # 4. связь сейчас
    $nowTxt = New-Object System.Collections.Generic.List[string]
    if ($ltGw) { $nowTxt.Add("до роутера ($gw): потеряно $($ltGw.Lost) из $($ltGw.N), задержка в среднем $(Ms $ltGw.Avg), максимум $(Ms $ltGw.Max)") } else { $nowTxt.Add('роутер (шлюз) не найден — ПК сейчас без сети') }
    $nowTxt.Add("до интернета (1.1.1.1): потеряно $($ltNet.Lost) из $($ltNet.N), задержка в среднем $(Ms $ltNet.Avg), максимум $(Ms $ltNet.Max)")
    $nowTxt.Add('DNS (' + $dnsSrv + '): ' + $(if ($dnsOk) { 'работает' } else { 'НЕ отвечает' }) + '; faceit.com:443 — ' + $(if ($tcpOk) { 'доступен' } else { 'НЕ доступен' }))
    if ($ltNet.Lost -eq $ltNet.N) {
        $w0 = @($wired | Where-Object Status -eq 'Up')
        $why = if (-not $wired) { 'Проводная сетевая карта не видна в системе — сломалась, отключена в BIOS или слетел драйвер.' }
               elseif (-not $w0) { 'Windows видит сетевой кабель как выдернутый: кабель, разъём, порт коммутатора или сама карта.' }
               elseif (-not $gw) { 'Кабель подключён, но у ПК нет адреса роутера — роутер не выдал адрес (DHCP).' }
               elseif ($ltGw.Lost -lt $ltGw.N) { 'Роутер отвечает, а дальше интернета нет — проблема в роутере или у провайдера. Проверьте, есть ли интернет на других ПК.' }
               else { 'Кабель подключён, но роутер не отвечает. Если на других ПК интернет есть — зависла сетевая карта этого ПК: отключите и включите адаптер в «Сетевых подключениях». Помогло — значит, карта/драйвер (пункт 4 меню и свежий драйвер).' }
        Find 3 'Прямо сейчас интернета нет' $why 'Пока не перезагружайте: проверьте интернет на соседнем ПК и сохраните этот отчёт — он записал состояние в момент обрыва.'
        $x = $script:F[$script:F.Count - 1]; $script:F.RemoveAt($script:F.Count - 1); $script:F.Insert(0, $x)
    }
    elseif ($ltGw -and $ltGw.Lost -gt 0 -and $ltGw.Lost -lt $ltGw.N) { Find 2 'Прямо сейчас теряются пакеты до роутера' "Потеряно $($ltGw.Lost) из $($ltGw.N). В исправной проводной сети до роутера не теряется ни одного — значит, плохой кабель, порт или карта." 'Замените кабель и порт коммутатора.' }
    elseif ($ltGw -and $ltGw.Max -gt 50) { Find 1 'Скачки задержки до роутера' "До $($ltGw.Max) мс (норма в проводной сети — 1–2 мс). Роутер перегружен или проблема с кабелем." '' }

    # ================= печать =================
    Say ''
    Say ('=' * 78) 'DarkGray'
    Say ("ПК {0} · {1} · работает после включения {2} · проверено {3}" -f $env:COMPUTERNAME, $os.Caption, (Dur $uptime), (Get-Date -Format 'dd.MM.yyyy HH:mm')) 'White'
    $nicLine = ($wired | ForEach-Object { "$($_.InterfaceDescription): $($_.Status), $($_.LinkSpeed), драйвер $($_.DriverVersion) от $($_.DriverDate)" }) -join '; '
    if (-not $nicLine) { $nicLine = 'проводная сетевая карта не найдена' }
    Say ('Сетевая карта: ' + $nicLine) 'Gray'
    Say ('Последние включения: ' + (($boots | Select-Object -Last 6 | ForEach-Object { (T $_.Time) + ' — ' + (BootName $_.Type) }) -join '; ')) 'Gray'
    Say ('Связь сейчас: ' + ($nowTxt -join '; ')) 'Gray'
    Say ('Наблюдение: ' + $(if (Watch-Installed) { 'включено' } else { 'выключено' }) + $(if ($wl.Count) { ", записей за период: $($wl.Count), обрывов поймано: $($wDown.Count)" } else { '' })) 'Gray'
    Say ('=' * 78) 'DarkGray'

    $main = @($script:F | Where-Object W -eq 3)
    $risk = @($script:F | Where-Object W -eq 2)
    $note = @($script:F | Where-Object W -eq 1)
    Say ''
    if ($main) {
        Say 'ВЫВОД — ЧТО НАШЛОСЬ' 'Yellow'
        foreach ($f in $main) { Say ''; Say ('■ ' + $f.Title) 'Yellow'; Say $f.Why; if ($f.Fix) { Say ('→ Что делать: ' + $f.Fix) 'Green' } }
    } else {
        Say 'ВЫВОД' 'Yellow'
        Say 'Следов самого обрыва в журналах Windows не нашлось. Это значит одно из двух:'
        Say '  • кабель и карта всё время были «на связи», а пропадало что-то дальше — карта зависала без записи в журнал, роутер или провайдер;'
        Say '  • обрыв был раньше, чем смотрели журналы (увеличьте число дней).'
        Say 'Чтобы узнать точно, включите наблюдение (пункт 2 меню): при следующем обрыве оно запишет, на каком участке пропала связь.' 'Green'
        Say 'И главный вопрос: пропадал ли интернет в это же время на других ПК? Если да — виноват роутер/коммутатор/провайдер, если нет — этот ПК.' 'Green'
    }
    if ($risk) {
        Say ''; Say 'ЧТО ЕЩЁ МОЖЕТ РВАТЬ СВЯЗЬ НА ЭТОМ ПК' 'Cyan'
        foreach ($f in $risk) { Say ''; Say ('• ' + $f.Title) 'Cyan'; Say $f.Why; if ($f.Fix) { Say ('→ ' + $f.Fix) 'Green' } }
    }
    if ($note) {
        Say ''; Say 'НА ЗАМЕТКУ' 'DarkCyan'
        foreach ($f in $note) { Say ('• ' + $f.Title + '. ' + $f.Why + $(if ($f.Fix) { ' → ' + $f.Fix } else { '' })) }
    }
    if (-not $main -and -not $risk) { Say ''; Say 'Настройки ПК, которые обычно рвут связь, в порядке.' 'Green' }

    # ================= файл отчёта =================
    $name = 'vexel-net-{0}-{1}.txt' -f $env:COMPUTERNAME, (Get-Date -Format 'yyyyMMdd-HHmm')
    $out = $null
    foreach ($d in @((Split-Path -Parent $env:VNC_BAT), [Environment]::GetFolderPath('CommonDocuments'))) {
        if (-not $d) { continue }
        try { [IO.File]::WriteAllText((Join-Path $d $name), '', $U8); $out = Join-Path $d $name; break } catch { }
    }
    if ($out) {
        $det = New-Object System.Collections.Generic.List[string]
        $det.Add(''); $det.Add('=' * 30 + ' ПОДРОБНОСТИ (для разбора) ' + '=' * 30)
        $det.Add('--- обрывы по журналам ---')
        foreach ($e in $episodes) { foreach ($s in $e.Items) { $det.Add(('{0}  {1,-8}  {2}' -f $s.Time.ToString('yyyy-MM-dd HH:mm:ss'), $s.Kind, $s.Text)) } }
        $det.Add('--- журнал наблюдения (без HOUR) ---')
        foreach ($x in $wl) { if ($x.Kind -ne 'HOUR') { $det.Add(('{0}  {1}  {2}' -f $x.Time.ToString('yyyy-MM-dd HH:mm:ss'), $x.Kind, $x.Raw)) } }
        $det.Add('--- включения ---')
        foreach ($b in $boots) { $det.Add(('{0}  {1}' -f $b.Time.ToString('yyyy-MM-dd HH:mm:ss'), (BootName $b.Type))) }
        $det.Add("--- HiberbootEnabled=$hb hiberfil=$hiberFile ASPM(AC)=$aspm DNS-1014=$($dnsTimes.Count) ---")
        $dump = {
            Get-NetAdapter | Format-Table Name, InterfaceDescription, Status, LinkSpeed, MacAddress, DriverVersion, DriverDate -AutoSize
            Get-NetAdapterPowerManagement | Format-List Name, AllowComputerToTurnOffDevice, DeviceSleepOnDisconnect, WakeOnMagicPacket
            foreach ($n in $wired) { Get-NetAdapterAdvancedProperty -Name $n.Name | Format-Table Name, DisplayName, DisplayValue, RegistryKeyword -AutoSize }
            foreach ($n in $wired) { Get-NetAdapterStatistics -Name $n.Name | Format-List * }
            Get-NetAdapterBinding -AllBindings | Where-Object Enabled | Format-Table Name, DisplayName, ComponentID -AutoSize
            ipconfig /all
            Get-NetConnectionProfile | Format-List
        }
        try { $det.Add((& $dump | Out-String -Width 220)) } catch { }
        [IO.File]::WriteAllText($out, (($script:R + $det) -join "`r`n"), $U8)
        Say ''
        Say "Отчёт сохранён: $out" 'White'
    }
}

# ---------- исправление ----------
function Run-Fix {
    Write-Host ''
    Write-Host 'Будет сделано:' -ForegroundColor Cyan
    Write-Host '  1. выключен «быстрый запуск» Windows;'
    Write-Host '  2. у проводной сетевой карты выключено энергосбережение (EEE, Green Ethernet и т. п.)'
    Write-Host '     и снята галочка «Разрешить отключение этого устройства для экономии энергии»;'
    Write-Host '  3. выключена экономия энергии линии PCI Express;'
    Write-Host '  4. сетевая карта перезапущена — связь пропадёт на 5–10 секунд.'
    Write-Host 'Не запускайте, пока на этом ПК идёт игра.' -ForegroundColor Yellow
    $a = Read-Host 'Продолжить? (Д/Н)'
    if ($a -notmatch '^(д|Д|y|Y)') { Write-Host 'Отменено.'; return }

    Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power' -Name HiberbootEnabled -Value 0 -Type DWord
    Write-Host '  быстрый запуск: выключен' -ForegroundColor Green
    $off = @('*EEE', 'EEELinkAdvertisement', 'AdvancedEEE', 'EnableGreenEthernet', 'PowerSavingMode', 'ReduceSpeedOnPowerDown', 'GigaLite', 'AutoPowerSaveModeEnabled', 'SavePowerNowEnabled', 'ULPMode')
    $nics = @(Get-Wired)
    foreach ($n in $nics) {
        Write-Host "  $($n.Name) ($($n.InterfaceDescription))"
        $found = 0
        foreach ($k in $off) {
            $p = Get-NetAdapterAdvancedProperty -Name $n.Name -AllProperties -RegistryKeyword $k -ErrorAction SilentlyContinue
            if (-not $p) { continue }
            $found++
            if ("$($p.RegistryValue)" -eq '0') { Write-Host "    $($p.DisplayName): уже выключено"; continue }
            try { Set-NetAdapterAdvancedProperty -Name $n.Name -RegistryKeyword $k -RegistryValue '0' -NoRestart -ErrorAction Stop; Write-Host "    $($p.DisplayName): выключено" -ForegroundColor Green }
            catch { Write-Host "    $($p.DisplayName): не удалось ($_)" -ForegroundColor Yellow }
        }
        if (-not $found) { Write-Host '    энергосбережения в настройках этой карты нет — менять нечего' }
        # PnPCapabilities = 24: Windows не отключает устройство для экономии энергии
        $cls = 'HKLM:\SYSTEM\CurrentControlSet\Control\Class\{4d36e972-e325-11ce-bfc1-08002be10318}'
        $key = Get-ChildItem $cls | Where-Object { (Get-ItemProperty $_.PSPath).NetCfgInstanceId -eq $n.InterfaceGuid } | Select-Object -First 1
        if ($key) { Set-ItemProperty $key.PSPath -Name PnPCapabilities -Value 24 -Type DWord; Write-Host '    отключение для экономии энергии: запрещено' -ForegroundColor Green }
    }
    powercfg /setacvalueindex SCHEME_CURRENT SUB_PCIEXPRESS ASPM 0 | Out-Null
    powercfg /setdcvalueindex SCHEME_CURRENT SUB_PCIEXPRESS ASPM 0 | Out-Null
    powercfg /setactive SCHEME_CURRENT | Out-Null
    Write-Host '  экономия энергии PCI Express: выключена' -ForegroundColor Green
    WL 'FIX' 'настройки исправлены, сетевая карта перезапущена'
    $nics | Restart-NetAdapter -ErrorAction SilentlyContinue
    Write-Host ''
    Write-Host 'Готово. Перезагрузите ПК («Перезагрузка», не «Завершение работы»), чтобы всё применилось.' -ForegroundColor Cyan
    Write-Host 'Повторите на остальных ПК клуба и понаблюдайте несколько дней.'
}

# ---------- меню ----------
if ($Mode -eq 'watch') { Run-Watch; return }

Write-Host ''
Write-Host 'Vexel — почему пропадает интернет на этом ПК' -ForegroundColor White
Write-Host ''
Write-Host '  1 — разобрать, что было (журналы Windows + проверка связи сейчас)'
Write-Host ('  2 — включить наблюдение: поймать следующий обрыв (работает незаметно, в том числе после перезагрузки)' + $(if (Watch-Installed) { '  [уже включено]' } else { '' }))
Write-Host '  3 — выключить наблюдение'
Write-Host '  4 — исправить настройки, которые часто рвут связь (быстрый запуск, энергосбережение карты)'
Write-Host ''
$c = Read-Host 'Выберите (Enter — 1)'
switch ($c) {
    '2' {
        try {
            Start-WatchTask
            Write-Host ''
            Write-Host 'Наблюдение включено. Каждые 2 секунды проверяется связь до роутера и до интернета; при обрыве записывается, на каком участке пропала связь.' -ForegroundColor Green
            Write-Host "Запись: $WatchLog (мало места, старое удаляется само). Работает и после перезагрузки."
            Write-Host 'Когда интернет пропадёт снова — после этого (можно и после перезагрузки) запустите этот файл и выберите 1.'
        } catch { Write-Host "Не удалось включить наблюдение: $_" -ForegroundColor Red }
    }
    '3' { Stop-WatchTask; Write-Host 'Наблюдение выключено. Записи остались в разборе (пункт 1).' -ForegroundColor Green }
    '4' { Run-Fix }
    default { Run-Analysis }
}
