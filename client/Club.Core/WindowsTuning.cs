using System.Diagnostics;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.Runtime.Versioning;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.RegularExpressions;
using Microsoft.Win32;

namespace Club.Core;

/// <summary>Итог проверки Windows: служба пишет его в windows.json, лаунчер передаёт на сервер.</summary>
public class WindowsState
{
    [JsonPropertyName("checked_at")] public long CheckedAt { get; set; }
    [JsonPropertyName("boot_at")] public long BootAt { get; set; }
    /// <summary>Настройку выключили при установке: только проверяем.</summary>
    [JsonPropertyName("off")] public bool Off { get; set; }
    [JsonPropertyName("changed")] public List<string> Changed { get; set; } = new();
    /// <summary>Что Vexel исправить не может (или не должен) — нужен человек.</summary>
    [JsonPropertyName("issues")] public List<string> Issues { get; set; } = new();
    /// <summary>Изменения сетевой карты применятся после перезагрузки.</summary>
    [JsonPropertyName("reboot")] public bool Reboot { get; set; }
    [JsonPropertyName("ip")] public string Ip { get; set; } = "";
    [JsonPropertyName("dhcp")] public bool Dhcp { get; set; }
}

/// <summary>
/// Настройка Windows для клуба. С этим чаще всего пропадает интернет посреди игры, а лечит только перезагрузка:
/// «быстрый запуск» (после «Завершения работы» драйверы не перезапускаются днями), энергосбережение сетевой карты
/// (EEE, Green Ethernet), отключение карты Windows ради экономии и экономия энергии шины PCI Express.
/// Заодно включается пробуждение по сети. Работает в службе (SYSTEM) при каждом её запуске: крупные обновления
/// Windows иногда возвращают «быстрый запуск». Сетевую карту посреди игры не перезапускаем — её настройки
/// вступят в силу после перезагрузки.
/// </summary>
public static class WindowsTuning
{
    public const string FileName = "windows.json";
    /// <summary>Файл-отметка в папке Vexel: установщик ставит его, если галочку «Настроить Windows» сняли.</summary>
    public const string OffMarker = "no-windows-tuning";

    private const string PowerKey = @"SYSTEM\CurrentControlSet\Control\Session Manager\Power";
    private const string NetClass = @"SYSTEM\CurrentControlSet\Control\Class\{4d36e972-e325-11ce-bfc1-08002be10318}";
    private const int NcfPhysical = 0x4;
    /// <summary>PnPCapabilities = 0x18: «Разрешить отключение этого устройства для экономии энергии» снята.</summary>
    public const int PnpNoPowerOff = 24;

    /// <summary>Ключи драйвера одинаковы на любом языке Windows; у каждого производителя свой набор.</summary>
    public static readonly (string Key, string Name)[] PowerSaving =
    {
        ("*EEE", "Energy-Efficient Ethernet"),
        ("EEELinkAdvertisement", "Energy-Efficient Ethernet"),
        ("AdvancedEEE", "Advanced EEE"),
        ("EnableGreenEthernet", "Green Ethernet"),
        ("PowerSavingMode", "энергосбережение"),
        ("ReduceSpeedOnPowerDown", "понижение скорости"),
        ("GigaLite", "Gigabit Lite"),
        ("AutoDisableGigabit", "отключение гигабита"),
        ("AutoPowerSaveModeEnabled", "автоэнергосбережение"),
        ("SavePowerNowEnabled", "энергосбережение"),
        ("ULPMode", "режим сверхнизкого потребления"),
    };

    public static readonly (string Key, string Name)[] Wake =
    {
        ("*WakeOnMagicPacket", "пробуждение по сети"),
        ("S5WakeOnLan", "пробуждение из выключенного состояния"),
        ("EnablePME", "пробуждение по сети"),
    };

    public record Change(string Key, string Name, string Value);

    /// <summary>
    /// Что поменять у сетевой карты. supported — ключи, которые знает драйвер (Ndi\Params), values — текущие
    /// значения с учётом значений драйвера по умолчанию.
    /// </summary>
    public static List<Change> PlanNic(ISet<string> supported, IReadOnlyDictionary<string, string> values)
    {
        var list = new List<Change>();
        void Want((string Key, string Name)[] keys, string v)
        {
            foreach (var (key, name) in keys)
                if (supported.Contains(key) && (values.TryGetValue(key, out var cur) ? cur : "") != v) list.Add(new Change(key, name, v));
        }
        Want(PowerSaving, "0");
        Want(Wake, "1");
        return list;
    }

    /// <summary>Значение «экономии энергии PCI Express» (от сети) из вывода powercfg /query; null — не понять.</summary>
    public static int? ParseAspm(string powercfgOutput)
    {
        var m = Regex.Match(powercfgOutput ?? "", @":\s*0x([0-9a-fA-F]{8})");
        return m.Success ? Convert.ToInt32(m.Groups[1].Value, 16) : null;
    }

    /// <summary>Карта с драйвером, который поставила сама Windows: в нём нет настроек энергосбережения.</summary>
    public static bool InboxDriver(string provider, string description) =>
        (provider ?? "").StartsWith("Microsoft", StringComparison.OrdinalIgnoreCase)
        && Regex.IsMatch(description ?? "", "Realtek|Intel|Killer", RegexOptions.IgnoreCase);

    /// <summary>Перезагрузка ещё нужна: прошлый раз что-то меняли, а ПК с тех пор не перезагружался.</summary>
    public static bool StillPending(WindowsState prev, long bootAt) =>
        prev != null && prev.Reboot && Math.Abs(prev.BootAt - bootAt) < 120;

    /// <summary>
    /// Переключатель из панели: "off" — ставим отметку «только проверять», "on" — убираем, "" или null — как решили при
    /// установке. true — отметка изменилась (тогда стоит проверить Windows сразу, не дожидаясь 6 часов).
    /// </summary>
    public static bool SetMode(string dir, string mode)
    {
        var marker = Path.Combine(dir, OffMarker);
        if (mode == "off" && !File.Exists(marker)) { File.WriteAllText(marker, ""); return true; }
        if (mode == "on" && File.Exists(marker)) { File.Delete(marker); return true; }
        return false;
    }

    public static WindowsState Load(string dir)
    {
        try { return JsonSerializer.Deserialize<WindowsState>(File.ReadAllText(Path.Combine(dir, FileName))); }
        catch { return null; }
    }

    /// <summary>Проверить и (если не выключено) исправить. Возвращает итог и пишет его в windows.json.</summary>
    [SupportedOSPlatform("windows")]
    public static WindowsState Run(string dir, Action<string> log)
    {
        var now = DateTimeOffset.UtcNow.ToUnixTimeSeconds();
        var st = new WindowsState
        {
            CheckedAt = now,
            BootAt = now - Environment.TickCount64 / 1000,
            Off = File.Exists(Path.Combine(dir, OffMarker)),
        };
        var apply = !st.Off;
        var nicChanged = false;

        void Try(string what, Action a)
        {
            try { a(); }
            catch (Exception ex) { log?.Invoke("windows: " + what + ": " + ex.Message); }
        }

        // 1. «Быстрый запуск»
        Try("быстрый запуск", () =>
        {
            using var k = Registry.LocalMachine.OpenSubKey(PowerKey, writable: apply);
            if (k == null || Convert.ToInt32(k.GetValue("HiberbootEnabled", 0)) == 0) return;
            if (!apply) { st.Issues.Add("Включён «быстрый запуск» Windows: из-за него пропадает интернет, а помогает только перезагрузка."); return; }
            k.SetValue("HiberbootEnabled", 0, RegistryValueKind.DWord);
            st.Changed.Add("выключен «быстрый запуск»");
        });

        // 2. Экономия энергии PCI Express (схема питания)
        Try("PCI Express", () =>
        {
            if (!File.Exists(Path.Combine(Environment.SystemDirectory, "powercfg.exe"))) return; // Wine
            var aspm = ParseAspm(Powercfg("/query SCHEME_CURRENT SUB_PCIEXPRESS ASPM"));
            if (aspm is null or 0) return;
            if (!apply) { st.Issues.Add("Включена экономия энергии шины PCI Express: сетевая карта может «отваливаться» до перезагрузки."); return; }
            Powercfg("/setacvalueindex SCHEME_CURRENT SUB_PCIEXPRESS ASPM 0");
            Powercfg("/setdcvalueindex SCHEME_CURRENT SUB_PCIEXPRESS ASPM 0");
            Powercfg("/setactive SCHEME_CURRENT");
            st.Changed.Add("выключена экономия энергии PCI Express");
        });

        // 3. Проводные сетевые карты
        Try("сетевые карты", () =>
        {
            var wired = NetworkInterface.GetAllNetworkInterfaces()
                .Where(n => n.NetworkInterfaceType is NetworkInterfaceType.Ethernet or NetworkInterfaceType.GigabitEthernet or NetworkInterfaceType.FastEthernetT)
                .ToList();
            using var cls = Registry.LocalMachine.OpenSubKey(NetClass);
            if (cls == null) return;
            foreach (var sub in cls.GetSubKeyNames())
            {
                if (!Regex.IsMatch(sub, @"^\d{4}$")) continue;
                using var k = cls.OpenSubKey(sub, writable: apply);
                if (k == null) continue;
                var id = k.GetValue("NetCfgInstanceId") as string ?? "";
                var nic = wired.FirstOrDefault(n => string.Equals(n.Id, id, StringComparison.OrdinalIgnoreCase));
                if (nic == null) continue;
                if ((Convert.ToInt32(k.GetValue("Characteristics", 0)) & NcfPhysical) == 0) continue; // виртуальная
                var desc = k.GetValue("DriverDesc") as string ?? nic.Description;
                if (MacAddresses.IsVirtual(desc)) continue;
                NicOne(k, nic, desc, apply, st, ref nicChanged);
            }
        });

        // 4. Адрес — сервер сравнит его с другими ПК
        Try("адрес", () =>
        {
            var main = NetworkInterface.GetAllNetworkInterfaces()
                .Where(n => n.OperationalStatus == OperationalStatus.Up && n.NetworkInterfaceType != NetworkInterfaceType.Loopback)
                .FirstOrDefault(n => n.GetIPProperties().GatewayAddresses.Any(g => g.Address.AddressFamily == AddressFamily.InterNetwork));
            if (main == null) return;
            var p = main.GetIPProperties();
            st.Ip = p.UnicastAddresses.FirstOrDefault(a => a.Address.AddressFamily == AddressFamily.InterNetwork)?.Address.ToString() ?? "";
            st.Dhcp = p.GetIPv4Properties()?.IsDhcpEnabled ?? false;
        });

        st.Reboot = nicChanged || StillPending(Load(dir), st.BootAt);
        if (st.Changed.Count > 0) log?.Invoke("windows: " + string.Join("; ", st.Changed) + (nicChanged ? " (карта — после перезагрузки)" : ""));
        foreach (var i in st.Issues) log?.Invoke("windows: " + i);
        try { File.WriteAllText(Path.Combine(dir, FileName), JsonSerializer.Serialize(st)); } catch (Exception ex) { log?.Invoke("windows.json: " + ex.Message); }
        return st;
    }

    [SupportedOSPlatform("windows")]
    private static void NicOne(RegistryKey k, NetworkInterface nic, string desc, bool apply, WindowsState st, ref bool changed)
    {
        var supported = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        var values = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        using (var pars = k.OpenSubKey(@"Ndi\Params"))
        {
            foreach (var name in pars?.GetSubKeyNames() ?? Array.Empty<string>())
            {
                supported.Add(name);
                using var p = pars.OpenSubKey(name);
                var v = k.GetValue(name) ?? p?.GetValue("default");
                if (v != null) values[name] = Convert.ToString(v)?.Trim() ?? "";
            }
        }
        var plan = PlanNic(supported, values);
        var pnp = Convert.ToInt32(k.GetValue("PnPCapabilities", 0));
        if (apply)
        {
            foreach (var c in plan) k.SetValue(c.Key, c.Value, RegistryValueKind.String);
            if (plan.Count > 0)
                st.Changed.Add(desc + ": " + string.Join(", ", plan.Select(c => (c.Value == "0" ? "выключено " : "включено ") + c.Name).Distinct()));
            if (pnp != PnpNoPowerOff)
            {
                k.SetValue("PnPCapabilities", PnpNoPowerOff, RegistryValueKind.DWord);
                st.Changed.Add(desc + ": Windows больше не отключает карту для экономии энергии");
            }
            changed |= plan.Count > 0 || pnp != PnpNoPowerOff;
        }
        else
        {
            var saving = plan.Where(c => c.Value == "0").Select(c => c.Name).Distinct().ToList();
            if (saving.Count > 0) st.Issues.Add(desc + ": включено энергосбережение (" + string.Join(", ", saving) + ") — из-за него рвётся связь.");
            if (pnp != PnpNoPowerOff) st.Issues.Add(desc + ": Windows разрешено отключать карту для экономии энергии.");
        }

        if (InboxDriver(k.GetValue("ProviderName") as string, desc))
            st.Issues.Add(desc + ": стоит стандартный драйвер Windows (" + (k.GetValue("DriverVersion") as string ?? "?") +
                          "), в нём нет настроек энергосбережения. Поставьте драйвер с сайта производителя карты или материнской платы.");

        // карта умеет 1 Гбит/с, а договорилась на меньшее — обычно повреждён кабель или разъём
        if (nic.OperationalStatus == OperationalStatus.Up && nic.Speed > 0 && nic.Speed < 1_000_000_000)
        {
            using var sd = k.OpenSubKey(@"Ndi\Params\*SpeedDuplex\enum");
            var forced = values.TryGetValue("*SpeedDuplex", out var cur) && cur != "0";
            if (sd?.GetValueNames().Contains("6") == true && !forced)
                st.Issues.Add(desc + ": работает на " + nic.Speed / 1_000_000 + " Мбит/с вместо 1 Гбит/с — проверьте кабель, разъёмы и порт коммутатора.");
        }
    }

    private static string Powercfg(string args)
    {
        using var p = Process.Start(new ProcessStartInfo(Path.Combine(Environment.SystemDirectory, "powercfg.exe"), args)
        {
            UseShellExecute = false, CreateNoWindow = true, RedirectStandardOutput = true, RedirectStandardError = true,
        });
        var o = p!.StandardOutput.ReadToEnd();
        if (!p.WaitForExit(15000)) { try { p.Kill(); } catch { } }
        return o;
    }
}
