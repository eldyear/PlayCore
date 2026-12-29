using System.Diagnostics;
using Club.Core;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;

namespace Club.Agent.Service;

/// <summary>
/// Служба-сторож: следит за heartbeat-файлом лаунчера и перезапускает его в сессии пользователя,
/// если тот умер или завис; раз в минуту проверяет обновления. Всё в одном цикле: сторож не должен
/// поднять старый лаунчер посреди замены файлов. Работает от SYSTEM, обычный пользователь её убить не может.
/// </summary>
public class WatchdogWorker : BackgroundService, Updater.IHost
{
    private static readonly string ShellExe = Path.Combine(AppContext.BaseDirectory, "ClubShell.exe");
    private readonly ILogger<WatchdogWorker> _logger;

    public WatchdogWorker(ILogger<WatchdogWorker> logger) => _logger = logger;

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        await Task.Yield();
        var heartbeat = Heartbeat.DefaultPath();
        var updater = new Updater(AppContext.BaseDirectory, this);
        Log("сторож " + AppVersion.Current + " запущен, лаунчер: " + ShellExe);

        try
        {
            // после автообновления в «Установленных приложениях» должна быть текущая версия
            using var k = Microsoft.Win32.Registry.LocalMachine.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Uninstall\Vexel", writable: true);
            k?.SetValue("DisplayVersion", AppVersion.Current);
        }
        catch { }

        try
        {
            if (await updater.ResumeAsync(stoppingToken)) return;
        }
        catch (OperationCanceledException) { return; }
        catch (Exception ex) { _logger.LogError(ex, "обновление"); Log("обновление: " + ex.Message); }

        // не все ПК сразу: после общего включения клуба они спрашивали бы сервер в одну секунду
        var nextCheck = DateTime.UtcNow.AddSeconds(Random.Shared.Next(20, 80));
        // настройка Windows для клуба: сразу и раз в 6 часов (обновления Windows иногда возвращают «быстрый запуск»)
        var nextTune = DateTime.UtcNow;
        while (!stoppingToken.IsCancellationRequested)
        {
            try
            {
                // лаунчер обновляет файл каждую секунду
                if (!Heartbeat.Fresh(heartbeat, 20) && RestartShell())
                {
                    Log("лаунчер не отвечал — перезапущен");
                    await Task.Delay(20000, stoppingToken); // время на запуск
                }
                if (DateTime.UtcNow >= nextTune)
                {
                    nextTune = DateTime.UtcNow.AddHours(6);
                    await Task.Run(() => WindowsTuning.Run(AppContext.BaseDirectory, Log), stoppingToken);
                }
                if (DateTime.UtcNow >= nextCheck)
                {
                    nextCheck = DateTime.UtcNow.AddSeconds(60);
                    if (await updater.CheckAsync(stoppingToken)) return;
                    if (WindowsTuning.SetMode(AppContext.BaseDirectory, updater.WindowsTune))
                    {
                        Log("windows: в панели " + (updater.WindowsTune == "on" ? "включена" : "выключена") + " настройка Windows");
                        nextTune = DateTime.UtcNow; // а лаунчер передаст итог с ближайшим отчётом о железе
                    }
                }
                await Task.Delay(2000, stoppingToken);
            }
            catch (OperationCanceledException) when (stoppingToken.IsCancellationRequested) { return; }
            catch (Exception ex)
            {
                _logger.LogError(ex, "ошибка watchdog");
                await Task.Delay(2000, CancellationToken.None);
            }
        }
    }

    public bool RestartShell() => ProcessLauncher.RestartShell(ShellExe);
    public void StopShell() => ProcessLauncher.KillShell(ShellExe);

    public bool SelfTest(string dir)
    {
        var psi = new ProcessStartInfo(Path.Combine(dir, "ClubAgent.Service.exe"), "--selftest") { UseShellExecute = false, CreateNoWindow = true };
        using var p = Process.Start(psi);
        if (p.WaitForExit(60000)) return p.ExitCode == 42;
        p.Kill();
        return false;
    }

    public void RestartService()
    {
        Log("служба перезапускается");
        // именно аварийное завершение: на обычную остановку Windows не отвечает перезапуском (sc failure … restart/5000)
        Process.GetCurrentProcess().Kill();
    }

    public void Log(string text)
    {
        _logger.LogInformation("{Text}", text);
        try
        {
            var path = Path.Combine(AppContext.BaseDirectory, "watchdog.log");
            if (File.Exists(path) && new FileInfo(path).Length > 1_000_000) File.Delete(path);
            File.AppendAllText(path, DateTime.Now.ToString("yyyy-MM-dd HH:mm:ss ") + text + Environment.NewLine);
        }
        catch { }
    }
}
