using System.Net;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace Club.Core;

/// <summary>Подключение нового ПК: поиск сервера, код из 6 цифр, запись agent.json. Без UI — чтобы проверять тестами.</summary>
public class Pairing
{
    public const string OldServer = "Сервер старой версии и не умеет подключать компьютеры по коду. Обновите сервер или выберите файл agent.json.";

    private readonly HttpClient _http;
    private readonly string _device;
    public string Server { get; private set; } = "";
    public string Code { get; private set; } = "";

    public Pairing(string device, HttpClient http = null)
    {
        _device = device;
        _http = http ?? new HttpClient { Timeout = TimeSpan.FromSeconds(5) };
    }

    /// <summary>Что имел в виду администратор: «192.168.1.10» — это http и, скорее всего, порт 8080.</summary>
    public static IReadOnlyList<string> Candidates(string input)
    {
        var s = (input ?? "").Trim().TrimEnd('/');
        if (s == "") return Array.Empty<string>();
        if (!s.Contains("://")) s = "http://" + s;
        if (!Uri.TryCreate(s, UriKind.Absolute, out var u) || (u.Scheme != "http" && u.Scheme != "https")) return Array.Empty<string>();
        var self = u.GetLeftPart(UriPartial.Authority);
        var hasPort = s[(s.IndexOf("://") + 3)..].Split('/')[0].Split(']')[^1].Contains(':');
        return hasPort || u.Scheme == "https" ? new[] { self } : new[] { self + ":8080", self };
    }

    /// <summary>Найти сервер Vexel. Исключение с понятным текстом, если не нашли.</summary>
    public async Task FindServerAsync(string input, CancellationToken ct = default)
    {
        var list = Candidates(input);
        if (list.Count == 0) throw new InvalidOperationException("Укажите адрес сервера, например 192.168.1.10:8080");
        foreach (var b in list)
            try
            {
                using var r = await _http.GetAsync(b + "/api/health", ct);
                if (!r.IsSuccessStatusCode) continue;
                using var d = JsonDocument.Parse(await r.Content.ReadAsStringAsync(ct));
                if (d.RootElement.TryGetProperty("status", out var s) && s.GetString() == "ok") { Server = b; return; }
            }
            catch (Exception ex) when (ex is HttpRequestException or JsonException or InvalidOperationException ||
                                       ex is TaskCanceledException && !ct.IsCancellationRequested) { }
        throw new InvalidOperationException("Сервер Vexel по этому адресу не отвечает. Проверьте адрес и что сервер включён.");
    }

    /// <summary>Объявить новый код. Код виден на экране, токен сервер отдаст после подтверждения в панели.</summary>
    public async Task StartAsync(CancellationToken ct = default)
    {
        for (var i = 0; i < 5; i++)
        {
            var code = RandomNumberGenerator.GetInt32(0, 1_000_000).ToString("D6");
            var body = new StringContent(JsonSerializer.Serialize(new { code, device = _device, kind = "pc" }), Encoding.UTF8, "application/json");
            using var r = await _http.PostAsync(Server + "/api/agent/pair/start", body, ct);
            if (r.StatusCode == HttpStatusCode.Conflict) continue; // код занят другим устройством
            if (r.StatusCode == HttpStatusCode.NotFound) throw new InvalidOperationException(OldServer);
            if (!r.IsSuccessStatusCode) throw new InvalidOperationException("Сервер не выдал код (" + (int)r.StatusCode + "). Попробуйте ещё раз.");
            using var d = JsonDocument.Parse(await r.Content.ReadAsStringAsync(ct));
            // сервер до 1.2.0 принял бы ПК за телевизор и превратил место в консоль
            if (!d.RootElement.TryGetProperty("kind", out var k) || k.GetString() != "pc") throw new InvalidOperationException(OldServer);
            Code = code;
            return;
        }
        throw new InvalidOperationException("Не удалось получить свободный код. Попробуйте ещё раз.");
    }

    public record Place(long Id, string Name, string Token);

    /// <summary>null — ещё не подтвердили. Если код устарел, берёт новый.</summary>
    public async Task<Place> PollAsync(CancellationToken ct = default)
    {
        using var r = await _http.GetAsync(Server + "/api/agent/pair/" + Code, ct);
        if (r.StatusCode == HttpStatusCode.NotFound) { await StartAsync(ct); return null; }
        if (!r.IsSuccessStatusCode) return null;
        using var d = JsonDocument.Parse(await r.Content.ReadAsStringAsync(ct));
        var e = d.RootElement;
        return e.TryGetProperty("token", out var t) ? new Place(e.GetProperty("pc_id").GetInt64(), e.GetProperty("pc_name").GetString(), t.GetString()) : null;
    }

    /// <summary>Вписать подключение в agent.json, сохранив остальные настройки (игры, NVIDIA и т. п.).</summary>
    public static void Save(string path, string server, Place place, string password)
    {
        JsonObject o = null;
        try { o = JsonNode.Parse(File.ReadAllText(path)) as JsonObject; } catch { }
        o ??= new JsonObject { ["poll_seconds"] = 2, ["low_threshold_minutes"] = 10 };
        o["server_url"] = server;
        o["pc_id"] = place.Id;
        o["pc_token"] = place.Token;
        o["local_admin_password"] = password;
        o.Remove("bind");
        o.Remove("image_key");
        var opt = new JsonSerializerOptions { WriteIndented = true, Encoder = System.Text.Encodings.Web.JavaScriptEncoder.UnsafeRelaxedJsonEscaping };
        File.WriteAllText(path, o.ToJsonString(opt));
    }

    /// <summary>Чего не хватает в agent.json; null — всё есть.</summary>
    public static string Problem(AgentConfig c)
    {
        if (string.IsNullOrWhiteSpace(c.ServerUrl)) return "В файле нет адреса сервера.";
        if (c.ByMac ? string.IsNullOrEmpty(c.ImageKey) : c.PcId <= 0 || string.IsNullOrEmpty(c.PcToken) || c.PcToken.StartsWith("PASTE_"))
            return "В файле нет данных подключения. Скачайте его в панели заново.";
        return PasswordProblem(c.LocalAdminPassword);
    }

    public static string PasswordProblem(string p) =>
        (p ?? "").Trim().Length < 6 || p.StartsWith("CHANGE_ME") ? "Аварийный пароль — не меньше 6 символов." : null;
}
