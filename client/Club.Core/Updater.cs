using System.Net.Http;
using System.Text;
using System.Text.Json;

namespace Club.Core;

/// <summary>
/// Автообновление лаунчера; работает внутри службы-сторожа. Порядок: сервер разрешил (за ПК никто не играет) →
/// скачали → проверили подпись → пробный запуск новой службы → закрыли лаунчер, заменили файлы → служба
/// перезапустилась уже новой → ждём, пока новый лаунчер проработает 30 секунд. Не дождались — вернули прежний.
/// </summary>
public class Updater
{
    /// <summary>Действия, которые зависят от Windows; в тестах — свои.</summary>
    public interface IHost
    {
        /// <summary>Закрыть лаунчер и запустить заново. false — за ПК нет пользователя киоска.</summary>
        bool RestartShell();
        void StopShell();
        /// <summary>Запускается ли новая служба из этой папки.</summary>
        bool SelfTest(string dir);
        /// <summary>Завершить службу: Windows запустит её снова, уже из новых файлов.</summary>
        void RestartService();
        void Log(string text);
    }

    public string PublicKey { get; set; } = UpdatePackage.DefaultPublicKey();
    /// <summary>Переключатель «Настраивать Windows» из панели: "on", "off", "" — как при установке; null — сервер не сказал.</summary>
    public string WindowsTune { get; private set; }
    public string Heartbeat { get; set; } = Core.Heartbeat.DefaultPath();
    public TimeSpan Stable { get; set; } = TimeSpan.FromSeconds(30);   // столько новый лаунчер должен проработать подряд
    public TimeSpan Deadline { get; set; } = TimeSpan.FromMinutes(3);  // иначе — откат
    public TimeSpan Step { get; set; } = TimeSpan.FromSeconds(1);

    private readonly string _dir;
    private readonly IHost _host;
    private readonly HttpClient _http;
    private readonly FileSwap _swap;

    public Updater(string appDir, IHost host, HttpClient http = null)
    {
        _dir = appDir;
        _host = host;
        _http = http ?? new HttpClient { Timeout = TimeSpan.FromMinutes(10) };
        _swap = new FileSwap(appDir);
    }

    private AgentConfig Config() => AgentConfig.Load(Path.Combine(_dir, "agent.json"));

    /// <summary>
    /// При запуске службы: закончить начатое обновление. true — служба сейчас перезапустится, продолжать нельзя.
    /// </summary>
    public async Task<bool> ResumeAsync(CancellationToken ct)
    {
        _swap.CleanJunk();
        var s = _swap.Load();
        if (s.Phase == "swap")
        {
            _host.Log("обновление " + s.Version + " оборвалось (питание?), возвращаем прежнюю версию");
            return Revert(s, "ПК выключился во время замены файлов");
        }
        if (s.Phase != "verify") return false;

        if (await VerifyAsync(s.Version, ct))
        {
            _host.Log("лаунчер обновлён до " + s.Version);
            _swap.Clear();
            await ReportAsync(s.Version, "");
            return false;
        }
        if (ct.IsCancellationRequested) return false; // ПК выключают — проверим после включения
        return Revert(s, "новая версия не запустилась");
    }

    private bool Revert(FileSwap.State s, string error)
    {
        _host.Log(error + "; возвращаем прежний лаунчер");
        _host.StopShell();
        _swap.Rollback(s, error);
        _host.RestartService();
        return true;
    }

    private async Task<bool> VerifyAsync(string version, CancellationToken ct)
    {
        // Пока никто не вошёл в Windows, лаунчеру негде запуститься — отсчёт не начинаем.
        while (!_host.RestartShell())
        {
            if (Core.Heartbeat.Running(Heartbeat, version)) break; // запустился сам при входе
            await Task.Delay(Step, ct);
        }
        DateTime end = DateTime.UtcNow + Deadline, good = default;
        var alive = false;
        while (DateTime.UtcNow < end)
        {
            await Task.Delay(Step, ct);
            if (!Core.Heartbeat.Running(Heartbeat, version)) { alive = false; continue; }
            if (!alive) { alive = true; good = DateTime.UtcNow; }
            if (DateTime.UtcNow - good >= Stable) return true;
        }
        return false;
    }

    /// <summary>Раз в минуту: спросить сервер и, если разрешено, обновиться. true — служба перезапускается.</summary>
    public async Task<bool> CheckAsync(CancellationToken ct)
    {
        var cfg = Config();
        // общий образ обновляют в самом образе: после перезагрузки ПК снова получил бы старые файлы
        if (cfg.ByMac || cfg.PcId <= 0 || string.IsNullOrEmpty(cfg.ServerUrl)) return false;

        var failed = _swap.Load();
        if (failed.Phase == "failed")
        {
            // пока сервер не узнал о неудаче, он предлагал бы тот же пакет по кругу
            if (!await ReportAsync(failed.Version, failed.Error)) return false;
            _swap.Clear();
        }

        var version = await OfferAsync(cfg, ct);
        if (version == "" || !AppVersion.Newer(version, AppVersion.Current)) return false;

        _host.Log("скачиваем лаунчер " + version);
        var file = Path.Combine(_swap.Work, "package.vxu");
        FileSwap.State plan;
        try
        {
            _swap.Clear();
            Directory.CreateDirectory(_swap.Work);
            using (var resp = await _http.SendAsync(Request(cfg, HttpMethod.Get, "/file?v=" + AppVersion.Current), HttpCompletionOption.ResponseHeadersRead, ct))
            {
                if (!resp.IsSuccessStatusCode) return false; // успели сесть за ПК — попробуем позже
                using var to = File.Create(file);
                await resp.Content.CopyToAsync(to, ct);
            }
            var got = UpdatePackage.Extract(file, _swap.New, PublicKey);
            // прежнюю подписанную версию с ошибками обратно не поставить
            if (!AppVersion.Newer(got, AppVersion.Current)) throw new InvalidDataException("версия " + got + " не новее " + AppVersion.Current);
            if (!_host.SelfTest(_swap.New)) throw new InvalidDataException("новая служба-сторож не запускается на этом ПК");
            version = got;
            plan = _swap.Plan(got);
        }
        catch (HttpRequestException) { return false; } // связь пропала — попробуем позже
        catch (IOException ex) { return await RejectAsync(version, "ошибка диска: " + ex.Message); }
        catch (Exception ex) when (ex is not OperationCanceledException) { return await RejectAsync(version, ex.Message); }
        finally { try { File.Delete(file); } catch { } }

        // пока качали, могли начать сеанс
        if (await OfferAsync(cfg, ct) == "") return false;

        _host.Log("ставим лаунчер " + version + ": файлов " + (plan.Replaced.Count + plan.Added.Count));
        _host.StopShell();
        try { _swap.Apply(plan); }
        catch (Exception ex) { return Revert(plan, "не удалось заменить файлы: " + ex.Message); }
        _host.RestartService();
        return true;
    }

    private async Task<bool> RejectAsync(string version, string error)
    {
        _host.Log("обновление " + version + " отклонено: " + error);
        _swap.Save(new FileSwap.State { Phase = "failed", Version = version, Error = error });
        if (await ReportAsync(version, error)) _swap.Clear();
        return false;
    }

    private static HttpRequestMessage Request(AgentConfig cfg, HttpMethod m, string tail)
    {
        var r = new HttpRequestMessage(m, cfg.ServerUrl.TrimEnd('/') + "/agent/update/" + cfg.PcId + tail);
        r.Headers.Add("X-PC-Token", cfg.PcToken);
        return r;
    }

    private async Task<string> OfferAsync(AgentConfig cfg, CancellationToken ct)
    {
        try
        {
            using var resp = await _http.SendAsync(Request(cfg, HttpMethod.Get, "?v=" + AppVersion.Current), ct);
            if (!resp.IsSuccessStatusCode) return "";
            using var doc = JsonDocument.Parse(await resp.Content.ReadAsStringAsync(ct));
            if (doc.RootElement.TryGetProperty("win_tune", out var tune) && tune.ValueKind == JsonValueKind.String) WindowsTune = tune.GetString();
            return doc.RootElement.GetProperty("version").GetString() ?? "";
        }
        catch (Exception ex) when (ex is HttpRequestException or JsonException) { return ""; } // нет связи или старый сервер
    }

    private async Task<bool> ReportAsync(string version, string error)
    {
        try
        {
            using var req = Request(Config(), HttpMethod.Post, "/result");
            req.Content = new StringContent(JsonSerializer.Serialize(new { version, error }), Encoding.UTF8, "application/json");
            using var resp = await _http.SendAsync(req);
            return resp.IsSuccessStatusCode;
        }
        catch { return false; }
    }
}
