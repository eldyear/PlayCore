using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Principal;
using System.Windows;
using Microsoft.Win32;

namespace Club.Shell;

/// <summary>
/// Установка/откат киоск-режима:
/// - замена оболочки Windows на агента;
/// - отключение Диспетчера задач и прочих комбинаций;
/// - регистрация службы-сторожа.
/// </summary>
public static class Installer
{
    private const string ServiceName = "GCAgentWatchdog";
    private const string WinlogonKey = @"Software\Microsoft\Windows NT\CurrentVersion\Winlogon";

    [DllImport("wtsapi32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool WTSQuerySessionInformation(IntPtr server, int session, int infoClass, out IntPtr buffer, out int bytes);
    [DllImport("wtsapi32.dll")] private static extern void WTSFreeMemory(IntPtr p);

    private const string VexelKey = @"Software\Vexel"; // HKLM: для кого включён киоск

    public static bool IsAdmin()
    {
        using var id = WindowsIdentity.GetCurrent();
        return new WindowsPrincipal(id).IsInRole(WindowsBuiltInRole.Administrator);
    }

    /// <summary>Учётная запись, для которой включится киоск: та, что сейчас за ПК.</summary>
    public static string KioskUserName()
    {
        using var k = KioskUser(out var name);
        return name.TrimStart('\\');
    }

    /// <summary>
    /// Реестр пользователя, который сейчас за ПК. При запуске «от администратора» под чужим
    /// паролем HKEY_CURRENT_USER принадлежит администратору — киоск установился бы ему.
    /// </summary>
    private static RegistryKey KioskUser(out string name)
    {
        name = SessionInfo(7) + "\\" + SessionInfo(5); // домен, имя
        try
        {
            var sid = new NTAccount(name).Translate(typeof(SecurityIdentifier)).Value;
            var key = Registry.Users.OpenSubKey(sid, writable: true);
            if (key != null) return key;
        }
        catch (Exception ex) { Log.Write("установка: " + ex.Message); }
        name = Environment.UserName;
        return Registry.CurrentUser;
    }

    private static string SessionInfo(int infoClass)
    {
        if (!WTSQuerySessionInformation(IntPtr.Zero, -1, infoClass, out var p, out _)) return "";
        try { return Marshal.PtrToStringUni(p); }
        finally { WTSFreeMemory(p); }
    }

    /// <summary>Запуск с -install: без окна мастера, agent.json уже лежит рядом. Возвращает код выхода.</summary>
    public static int Install(string shellExe, bool quiet)
    {
        string text;
        var ok = false;
        if (!IsAdmin()) text = "Запустите эту команду от имени администратора.";
        else
        {
            // без аварийного пароля из киоска не выйти, пока нет связи с сервером, — не ставим
            var cfgPath = Path.Combine(Path.GetDirectoryName(shellExe) ?? AppContext.BaseDirectory, "agent.json");
            var problem = File.Exists(cfgPath) ? Club.Core.Pairing.Problem(Club.Core.AgentConfig.Load(cfgPath))
                : "Рядом с ClubShell.exe нет agent.json. Запустите VexelSetup.exe или скачайте файл в панели.";
            if (problem != null) text = problem;
            else
            {
                ok = Apply(shellExe, out text);
                if (ok) text += "\n\nГотово. Перезагрузите ПК.";
            }
        }
        Finish("установка", text, ok, quiet);
        return ok ? 0 : 1;
    }

    private static void Finish(string what, string text, bool ok, bool quiet)
    {
        Log.Write(what + ": " + text.Replace("\n", " | "));
        if (!quiet) MessageBox.Show(text, "Vexel — " + what, MessageBoxButton.OK, ok ? MessageBoxImage.Information : MessageBoxImage.Warning);
    }

    /// <summary>Включить киоск: служба-сторож, затем оболочка и запреты. Если служба не встала, рабочий стол не трогаем.</summary>
    public static bool Apply(string shellExe, out string report)
    {
        var serviceExe = Path.Combine(Path.GetDirectoryName(shellExe) ?? AppContext.BaseDirectory, "ClubAgent.Service.exe");
        if (!File.Exists(serviceExe))
        {
            report = "Рядом с ClubShell.exe нет ClubAgent.Service.exe. Без службы-сторожа лаунчер не поднимется после сбоя " +
                     "и не будет обновляться. Установите Vexel заново.";
            return false;
        }
        try
        {
            RunSc("stop " + ServiceName, throwOnError: false);   // переустановка поверх старой
            RunSc("delete " + ServiceName, throwOnError: false);
            // кавычки внутри binPath обязательны для путей с пробелами
            for (var i = 0; ; i++)
                try { RunSc($"create {ServiceName} binPath= \"\\\"{serviceExe}\\\"\" start= auto DisplayName= \"Vexel\""); break; }
                catch (InvalidOperationException) when (i < 10) { System.Threading.Thread.Sleep(500); } // прежняя служба ещё удаляется
            // без этого служба не перезапустится ни после сбоя, ни после автообновления
            RunSc($"failure {ServiceName} reset= 60 actions= restart/5000");
        }
        catch (Exception ex)
        {
            report = "Служба-сторож не установлена: " + ex.Message;
            return false;
        }
        try
        {
            using var user = KioskUser(out var userName);
            using (var sys = user.CreateSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\System"))
                foreach (var n in SystemPolicies) sys.SetValue(n, 1, RegistryValueKind.DWord);
            using (var explorer = user.CreateSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\Explorer"))
                explorer.SetValue("NoLogoff", 1, RegistryValueKind.DWord);
            using (var vexel = Registry.LocalMachine.CreateSubKey(VexelKey))
                vexel.SetValue("KioskSid", Sid(user)); // чтобы снять киоск, даже если удаляют из-под другой учётной записи
            using (var winlogon = user.CreateSubKey(WinlogonKey))
                winlogon.SetValue("Shell", $"\"{shellExe}\""); // последним: всё остальное уже на месте
            report = "Киоск включён для пользователя " + userName.TrimStart('\\') + ".";
            return true;
        }
        catch (Exception ex)
        {
            report = "Не удалось включить киоск: " + ex.Message;
            return false;
        }
    }

    private static readonly string[] SystemPolicies = { "DisableTaskMgr", "DisableLockWorkstation", "DisableChangePassword" };

    private static string Sid(RegistryKey user)
    {
        var tail = user.Name[(user.Name.IndexOf('\\') + 1)..]; // HKEY_USERS\S-1-5-…
        if (tail.StartsWith("S-1-")) return tail;
        using var id = WindowsIdentity.GetCurrent();
        return id.User?.Value ?? "";
    }

    /// <summary>
    /// Снять киоск у всех, у кого он включён. Иначе после удаления файлов такой пользователь вошёл бы в чёрный экран.
    /// </summary>
    public static int Uninstall(bool quiet)
    {
        var problems = new List<string>();
        if (!IsAdmin()) problems.Add("Запустите удаление от имени администратора.");
        else
        {
            foreach (var sid in Registry.Users.GetSubKeyNames())
                try { using var u = Registry.Users.OpenSubKey(sid, writable: true); if (u != null) Release(u); }
                catch (Exception ex) when (ex is System.Security.SecurityException or UnauthorizedAccessException or IOException) { }
            using (var vexel = Registry.LocalMachine.OpenSubKey(VexelKey))
                if (vexel?.GetValue("KioskSid") is string sid && sid != "" && !Loaded(sid))
                    try { ReleaseOffline(sid); }
                    catch (Exception ex) { problems.Add("Киоск не снят у игрового пользователя: войдите под ним и повторите удаление. (" + ex.Message + ")"); }
            if (problems.Count == 0)
                try
                {
                    RunSc("stop " + ServiceName, throwOnError: false); // служба может быть уже остановлена
                    RunSc("delete " + ServiceName, throwOnError: false);
                    Registry.LocalMachine.DeleteSubKeyTree(VexelKey, throwOnMissingSubKey: false);
                }
                catch (Exception ex) { problems.Add("Служба не удалена: " + ex.Message); }
        }
        var ok = problems.Count == 0;
        Finish("удаление", ok ? "Киоск выключен, рабочий стол Windows возвращён. Перезагрузите ПК." : string.Join("\n", problems), ok, quiet);
        return ok ? 0 : 1;
    }

    private static bool Loaded(string sid) { using var k = Registry.Users.OpenSubKey(sid); return k != null; }

    private static void Release(RegistryKey user)
    {
        using var winlogon = user.OpenSubKey(WinlogonKey, writable: true);
        if (winlogon?.GetValue("Shell") is not string shell || !shell.Contains("ClubShell", StringComparison.OrdinalIgnoreCase)) return;
        winlogon.DeleteValue("Shell", throwOnMissingValue: false); // снова общая оболочка Windows
        using (var sys = user.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\System", writable: true))
            foreach (var n in SystemPolicies) sys?.DeleteValue(n, throwOnMissingValue: false);
        using (var explorer = user.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Policies\Explorer", writable: true))
            explorer?.DeleteValue("NoLogoff", throwOnMissingValue: false);
    }

    /// <summary>Игровой пользователь не в системе: подключаем его файл реестра сами.</summary>
    private static void ReleaseOffline(string sid)
    {
        using var profile = Registry.LocalMachine.OpenSubKey(@"SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\" + sid);
        if (profile?.GetValue("ProfileImagePath") is not string dir) return; // учётную запись удалили
        var hive = Path.Combine(dir, "NTUSER.DAT");
        if (!File.Exists(hive)) return;
        const string tmp = "VexelUninstall";
        Run("reg.exe", $"load HKU\\{tmp} \"{hive}\"");
        try { using var u = Registry.Users.OpenSubKey(tmp, writable: true); Release(u); }
        finally
        {
            GC.Collect(); GC.WaitForPendingFinalizers(); // иначе ветка «занята» и не выгрузится
            Run("reg.exe", $"unload HKU\\{tmp}", throwOnError: false);
        }
    }

    private static void RunSc(string arguments, bool throwOnError = true) => Run("sc.exe", arguments, throwOnError);

    private static void Run(string exe, string arguments, bool throwOnError = true)
    {
        var psi = new ProcessStartInfo(Path.Combine(Environment.SystemDirectory, exe), arguments)
        {
            UseShellExecute = false,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            CreateNoWindow = true
        };
        using var p = Process.Start(psi);
        var output = p.StandardOutput.ReadToEnd() + p.StandardError.ReadToEnd();
        p.WaitForExit();
        if (p.ExitCode != 0 && throwOnError)
            throw new InvalidOperationException($"{exe} {arguments} → код {p.ExitCode}: {output.Trim()}");
    }
}
