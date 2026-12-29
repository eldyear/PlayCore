using System.Net.Http;
using System.Text;
using System.Text.Json;

namespace Club.Core;

/// <summary>
/// HTTP-клиент сервера: опрос статуса, подтверждение команд, отчёт железа, проверка пароля.
/// Переносимая логика — не зависит от UI и Windows.
/// </summary>
public class ServerClient
{
    private readonly AgentConfig _cfg;
    private readonly HttpClient _http;

    public ServerClient(AgentConfig cfg, HttpClient http = null)
    {
        _cfg = cfg;
        _http = http ?? new HttpClient { Timeout = TimeSpan.FromSeconds(5) };
    }

    private string Base => _cfg.ServerUrl.TrimEnd('/');

    /// <summary>
    /// Общий образ: спросить у сервера, какой это ПК. Узнали — номер и токен записаны в конфиг (только в памяти).
    /// null — узнали; иначе MAC, который администратор должен подтвердить в панели.
    /// </summary>
    public async Task<string> IdentifyAsync(IReadOnlyList<string> macs, string host)
    {
        using var resp = await PostJsonRawAsync("/api/agent/identify", new { key = _cfg.ImageKey, macs, host });
        await EnsureOkAsync(resp);
        using var doc = JsonDocument.Parse(await resp.Content.ReadAsStringAsync());
        var root = doc.RootElement;
        if (root.TryGetProperty("pending", out _)) return root.GetProperty("mac").GetString() ?? "";
        _cfg.PcToken = root.GetProperty("token").GetString() ?? "";
        _cfg.PcId = root.GetProperty("pc_id").GetInt64();
        return null;
    }

    public async Task<AgentStatus> GetStatusAsync()
    {
        using var req = new HttpRequestMessage(HttpMethod.Get, $"{Base}/agent/status/{_cfg.PcId}");
        req.Headers.Add("X-PC-Token", _cfg.PcToken);
        req.Headers.Add("X-Vexel-Version", AppVersion.Current);
        if (_cfg.ByMac) req.Headers.Add("X-Vexel-Image", "1");
        using var resp = await _http.SendAsync(req);
        await EnsureOkAsync(resp);
        var json = await resp.Content.ReadAsStringAsync();
        return JsonSerializer.Deserialize<AgentStatus>(json, new JsonSerializerOptions { PropertyNameCaseInsensitive = true }) ?? new AgentStatus();
    }

    public async Task AckCommandAsync(long commandId, string status)
    {
        await PostJsonAsync("/api/agent/command-ack", new { id = commandId, status });
    }

    public async Task AckMessageAsync(long messageId)
    {
        await PostJsonAsync("/api/agent/message-ack", new { id = messageId });
    }

    public async Task PostHardwareAsync(HardwareReport report)
    {
        await PostJsonAsync("/api/agent/hardware", new { pc_id = _cfg.PcId, cpu = report.Cpu, ram = report.Ram, gpu = report.Gpu, disks = report.Disks, shell_ok = report.ShellOk, mac = report.Mac, windows = report.Windows });
    }

    public async Task PostShellStatusAsync(bool shellOk)
    {
        await PostJsonAsync("/api/agent/shell", new { pc_id = _cfg.PcId, shell_ok = shellOk });
    }

    public async Task<ClientLoginResult> ClientLoginAsync(string login, string password)
    {
        var resp = await PostJsonRawAsync("/api/agent/client-login", new { pc_id = _cfg.PcId, login, password });
        await EnsureOkAsync(resp);
        var json = await resp.Content.ReadAsStringAsync();
        var obj = JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(json);
        var result = new ClientLoginResult();
        if (obj != null)
        {
            if (obj.TryGetValue("client", out var clientEl))
                result.Client = clientEl.Deserialize<ClientInfo>() ?? new ClientInfo();
            if (obj.TryGetValue("session_started", out var startedEl))
                result.SessionStarted = startedEl.GetBoolean();
            if (obj.TryGetValue("message", out var msgEl))
                result.Message = msgEl.GetString() ?? "";
        }
        return result;
    }

    public async Task<ClientInfo> ClientRegisterAsync(string name, string phone, string password)
    {
        var resp = await PostJsonRawAsync("/api/agent/client-register", new { pc_id = _cfg.PcId, name, phone, password });
        await EnsureOkAsync(resp);
        var json = await resp.Content.ReadAsStringAsync();
        var obj = JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(json);
        if (obj != null && obj.TryGetValue("client", out var clientEl))
            return clientEl.Deserialize<ClientInfo>() ?? new ClientInfo();
        return new ClientInfo();
    }

    public async Task<Dictionary<string, JsonElement>> ClientLogoutAsync()
    {
        var resp = await PostJsonRawAsync("/api/agent/client-logout", new { pc_id = _cfg.PcId });
        await EnsureOkAsync(resp);
        var json = await resp.Content.ReadAsStringAsync();
        return JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(json) ?? new Dictionary<string, JsonElement>();
    }

    public async Task CallAdminAsync(string reason)
    {
        await PostJsonAsync("/api/agent/call", new { pc_id = _cfg.PcId, reason });
    }

    public async Task<OffersResult> GetOffersAsync()
    {
        using var req = new HttpRequestMessage(HttpMethod.Get, $"{Base}/agent/offers/{_cfg.PcId}");
        req.Headers.Add("X-PC-Token", _cfg.PcToken);
        using var resp = await _http.SendAsync(req);
        await EnsureOkAsync(resp);
        return JsonSerializer.Deserialize<OffersResult>(await resp.Content.ReadAsStringAsync()) ?? new OffersResult();
    }

    /// <summary>Купить пакет (tariffId) или время (minutes): pay — balance или bonus.</summary>
    public async Task<Dictionary<string, JsonElement>> BuyTimeAsync(long tariffId, long minutes, string pay)
    {
        var resp = await PostJsonRawAsync("/api/agent/buy-time", new { pc_id = _cfg.PcId, tariff_id = tariffId, minutes, pay });
        await EnsureOkAsync(resp);
        return JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(await resp.Content.ReadAsStringAsync()) ?? new();
    }

    /// <summary>Промокод на бонусы. Возвращает число начисленных бонусов.</summary>
    public async Task<long> ApplyPromoAsync(string code)
    {
        var resp = await PostJsonRawAsync("/api/agent/promo", new { pc_id = _cfg.PcId, code });
        await EnsureOkAsync(resp);
        var obj = JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(await resp.Content.ReadAsStringAsync());
        return obj != null && obj.TryGetValue("points", out var p) ? p.GetInt64() : 0;
    }

    public async Task<Dictionary<string, JsonElement>> BuyAsync(long productId, long qty = 1, string pay = "balance")
    {
        var resp = await PostJsonRawAsync("/api/agent/buy", new { pc_id = _cfg.PcId, product_id = productId, qty, pay });
        await EnsureOkAsync(resp);
        var json = await resp.Content.ReadAsStringAsync();
        return JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(json) ?? new Dictionary<string, JsonElement>();
    }

    public async Task<List<ProductInfo>> GetProductsAsync()
    {
        try
        {
            using var req = new HttpRequestMessage(HttpMethod.Get, $"{Base}/agent/products/{_cfg.PcId}");
            req.Headers.Add("X-PC-Token", _cfg.PcToken);
            using var resp = await _http.SendAsync(req);
            await EnsureOkAsync(resp);
            var json = await resp.Content.ReadAsStringAsync();
            var obj = JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(json);
            if (obj != null && obj.TryGetValue("products", out var productsEl))
                return productsEl.Deserialize<List<ProductInfo>>() ?? new List<ProductInfo>();
            return new List<ProductInfo>();
        }
        catch
        {
            return new List<ProductInfo>();
        }
    }

    /// <summary>Проверка пароля администратора: null — верный, иначе текст ошибки.</summary>
    public async Task<string> ExitAuthAsync(string password)
    {
        try
        {
            await PostJsonAsync("/api/agent/exit-auth", new { password });
            return null;
        }
        catch (HttpRequestException ex) when (ex.StatusCode != null) { return ex.Message; }
        catch { return "Нет связи с сервером"; }
    }

    /// <summary>Ошибку сервера показываем его же словами («Недостаточно баланса»), а не «402 Payment Required».</summary>
    private static async Task EnsureOkAsync(HttpResponseMessage resp)
    {
        if (resp.IsSuccessStatusCode) return;
        var text = "Ошибка сервера (" + (int)resp.StatusCode + ")";
        try
        {
            using var doc = JsonDocument.Parse(await resp.Content.ReadAsStringAsync());
            text = doc.RootElement.GetProperty("error").GetString() ?? text;
        }
        catch { }
        throw new HttpRequestException(text, null, resp.StatusCode);
    }

    /// <summary>Скачивает фоновое изображение с сервера (null — фона нет).</summary>
    public async Task<byte[]> GetBackgroundAsync()
    {
        try
        {
            using var req = new HttpRequestMessage(HttpMethod.Get, $"{Base}/api/background");
            using var resp = await _http.SendAsync(req);
            if (!resp.IsSuccessStatusCode) return null;
            return await resp.Content.ReadAsByteArrayAsync();
        }
        catch
        {
            return null;
        }
    }

    /// <summary>Скачивает кастомную обложку по имени (null — нет). Имя — как имя ярлыка в нижнем регистре.</summary>
    public async Task<byte[]> GetCustomCoverAsync(string name)
    {
        try
        {
            using var req = new HttpRequestMessage(HttpMethod.Get, $"{Base}/api/covers/{Uri.EscapeDataString(name)}");
            using var resp = await _http.SendAsync(req);
            if (!resp.IsSuccessStatusCode) return null;
            return await resp.Content.ReadAsByteArrayAsync();
        }
        catch
        {
            return null;
        }
    }

    private async Task<HttpResponseMessage> PostJsonRawAsync(string path, object body)
    {
        using var req = new HttpRequestMessage(HttpMethod.Post, Base + path);
        req.Headers.Add("X-PC-Token", _cfg.PcToken);
        req.Content = new StringContent(JsonSerializer.Serialize(body), Encoding.UTF8, "application/json");
        return await _http.SendAsync(req);
    }

    private async Task PostJsonAsync(string path, object body)
    {
        using var resp = await PostJsonRawAsync(path, body);
        await EnsureOkAsync(resp);
    }
}
