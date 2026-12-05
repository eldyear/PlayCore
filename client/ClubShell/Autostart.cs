using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using Microsoft.Win32;

namespace Club.Shell;

/// <summary>
/// Автозагрузка Windows. Её выполняет Проводник, а когда оболочкой стоит лаунчер, Проводника нет —
/// и Tailscale, драйверные утилиты, античиты и прочее из автозагрузки не стартуют. Делаем это сами,
/// один раз за включение ПК (сторож может перезапускать лаунчер, программы не должны плодиться).
/// Отключённое в «Диспетчере задач → Автозагрузка» пропускаем.
/// </summary>
public static class Autostart
{
    private const string RunKey = @"Software\Microsoft\Windows\CurrentVersion\Run";
    private const string ApprovedKey = @"Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\";

    public static void RunOnce()
    {
        try
        {
            if (AlreadyDoneThisBoot()) return;
            var started = 0;
            foreach (var (approved, cmd, name) in Entries())
            {
                if (!approved) { Log.Write("автозагрузка: отключено, пропуск: " + name); continue; }
                if (Start(cmd)) started++;
            }
            Log.Write("автозагрузка: запущено " + started);
        }
        catch (Exception ex) { Log.Write("автозагрузка: " + ex.Message); }
    }

    private static IEnumerable<(bool approved, string cmd, string name)> Entries()
    {
        // HKLM (64- и 32-битный разделы) и HKCU
        foreach (var (hive, view, approvedSub) in new[]
                 {
                     (RegistryHive.LocalMachine, RegistryView.Registry64, "Run"),
                     (RegistryHive.LocalMachine, RegistryView.Registry32, "Run32"),
                     (RegistryHive.CurrentUser, RegistryView.Default, "Run"),
                 })
        {
            using var root = RegistryKey.OpenBaseKey(hive, view);
            using var run = root.OpenSubKey(RunKey);
            if (run == null) continue;
            using var approved = root.OpenSubKey(ApprovedKey + approvedSub);
            foreach (var name in run.GetValueNames())
            {
                if (run.GetValue(name) is not string cmd || string.IsNullOrWhiteSpace(cmd)) continue;
                if (cmd.Contains("ClubShell", StringComparison.OrdinalIgnoreCase)) continue;
                yield return (Enabled(approved, name), cmd, name);
            }
        }

        // папки «Автозагрузка» пользователя и общая
        foreach (var dir in new[] { Environment.SpecialFolder.Startup, Environment.SpecialFolder.CommonStartup })
        {
            var path = Environment.GetFolderPath(dir);
            if (string.IsNullOrEmpty(path) || !Directory.Exists(path)) continue;
            var approvedSub = "StartupFolder";
            using var approved = (dir == Environment.SpecialFolder.Startup ? Registry.CurrentUser : Registry.LocalMachine).OpenSubKey(ApprovedKey + approvedSub);
            foreach (var file in Directory.GetFiles(path))
            {
                var name = Path.GetFileName(file);
                if (name.Equals("desktop.ini", StringComparison.OrdinalIgnoreCase)) continue;
                yield return (Enabled(approved, name), "\"" + file + "\"", name);
            }
        }
    }

    /// <summary>StartupApproved: первый байт с младшим битом 1 — отключено пользователем.</summary>
    private static bool Enabled(RegistryKey approved, string name) =>
        approved?.GetValue(name) is not byte[] b || b.Length == 0 || (b[0] & 1) == 0;

    private static bool Start(string command)
    {
        try
        {
            var (file, args) = Split(Environment.ExpandEnvironmentVariables(command));
            if (string.IsNullOrEmpty(file)) return false;
            // программа уже работает (например, лаунчер перезапущен сторожем) — второй раз не запускаем
            if (file.EndsWith(".exe", StringComparison.OrdinalIgnoreCase) &&
                Process.GetProcessesByName(Path.GetFileNameWithoutExtension(file)).Length > 0) return false;
            Process.Start(new ProcessStartInfo(file, args) { UseShellExecute = true, WorkingDirectory = Path.GetDirectoryName(file) ?? "" });
            Log.Write("автозагрузка: " + Path.GetFileName(file));
            return true;
        }
        catch (Exception ex) { Log.Write("автозагрузка: не запустилось " + command + ": " + ex.Message); return false; }
    }

    /// <summary>"C:\a b\x.exe" -y  или  C:\a b\x.exe -y  →  (путь, аргументы).</summary>
    internal static (string file, string args) Split(string cmd)
    {
        cmd = cmd.Trim();
        if (cmd.StartsWith("\""))
        {
            var end = cmd.IndexOf('"', 1);
            if (end < 0) return (cmd.Trim('"'), "");
            return (cmd.Substring(1, end - 1), cmd[(end + 1)..].Trim());
        }
        var exe = cmd.IndexOf(".exe", StringComparison.OrdinalIgnoreCase);
        if (exe > 0 && (exe + 4 == cmd.Length || cmd[exe + 4] == ' '))
            return (cmd[..(exe + 4)], cmd[(exe + 4)..].Trim());
        var sp = cmd.IndexOf(' ');
        return sp < 0 ? (cmd, "") : (cmd[..sp], cmd[(sp + 1)..].Trim());
    }

    /// <summary>Метка с временем включения ПК: совпадает — автозагрузку в эту сессию уже выполняли.</summary>
    private static bool AlreadyDoneThisBoot()
    {
        var boot = DateTime.UtcNow - TimeSpan.FromMilliseconds(Environment.TickCount64);
        var dir = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Vexel");
        var stamp = Path.Combine(dir, "autostart.stamp");
        try
        {
            if (File.Exists(stamp) && long.TryParse(File.ReadAllText(stamp), out var t) &&
                Math.Abs((DateTime.FromBinary(t) - boot).TotalMinutes) < 2) return true;
            Directory.CreateDirectory(dir);
            File.WriteAllText(stamp, boot.ToBinary().ToString());
        }
        catch { }
        return false;
    }
}
