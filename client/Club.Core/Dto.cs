using System.Text.Json.Serialization;

namespace Club.Core;

public class PendingCommand
{
    [JsonPropertyName("id")] public long Id { get; set; }
    [JsonPropertyName("kind")] public string Kind { get; set; } = "";
}

public class AgentStatus
{
    [JsonPropertyName("pc_id")] public long PcId { get; set; }
    [JsonPropertyName("pc_name")] public string PcName { get; set; } = "";
    [JsonPropertyName("zone")] public string Zone { get; set; } = "";
    [JsonPropertyName("club_name")] public string ClubName { get; set; } = "";
    [JsonPropertyName("locked")] public bool Locked { get; set; }
    [JsonPropertyName("paused")] public bool Paused { get; set; }
    [JsonPropertyName("remaining_seconds")] public long RemainingSeconds { get; set; }
    [JsonPropertyName("ends_at")] public long EndsAt { get; set; }
    [JsonPropertyName("client_name")] public string ClientName { get; set; } = "";
    [JsonPropertyName("client_id")] public long ClientId { get; set; }
    [JsonPropertyName("client_balance")] public double ClientBalance { get; set; }
    [JsonPropertyName("client_bonus_points")] public long ClientBonusPoints { get; set; }
    [JsonPropertyName("session_started_at")] public long SessionStartedAt { get; set; }
    [JsonPropertyName("session_open")] public bool SessionOpen { get; set; }
    [JsonPropertyName("session_id")] public long SessionId { get; set; }
    [JsonPropertyName("close_games_minutes")] public long CloseGamesMinutes { get; set; }
    [JsonPropertyName("server_time")] public long ServerTime { get; set; }
    [JsonPropertyName("background_version")] public long BackgroundVersion { get; set; }
    [JsonPropertyName("commands")] public List<PendingCommand> Commands { get; set; } = new();
    [JsonPropertyName("announcements")] public List<AnnouncementInfo> Announcements { get; set; } = new();
    [JsonPropertyName("messages")] public List<PendingMessage> Messages { get; set; } = new();
    [JsonPropertyName("booking")] public BookingHold? Booking { get; set; }
    [JsonPropertyName("client_level")] public string ClientLevel { get; set; } = "";
}

/// <summary>ПК удерживается под бронь.</summary>
public class BookingHold
{
    [JsonPropertyName("start_at")] public long StartAt { get; set; }
    [JsonPropertyName("end_at")] public long EndAt { get; set; }
    [JsonPropertyName("client")] public string Client { get; set; } = "";
    [JsonPropertyName("client_id")] public long ClientId { get; set; }
}

/// <summary>Пакет или время, которое игрок может купить сам.</summary>
public class Offer
{
    [JsonPropertyName("tariff_id")] public long TariffId { get; set; }
    [JsonPropertyName("name")] public string Name { get; set; } = "";
    [JsonPropertyName("minutes")] public long Minutes { get; set; }
    [JsonPropertyName("price")] public double Price { get; set; }
    [JsonPropertyName("package")] public bool Package { get; set; }
}

public class LevelInfo
{
    [JsonPropertyName("name")] public string Name { get; set; } = "";
    [JsonPropertyName("spent")] public double Spent { get; set; }
    [JsonPropertyName("next")] public string Next { get; set; } = "";
    [JsonPropertyName("next_at")] public double NextAt { get; set; }
    [JsonPropertyName("cashback_percent")] public double CashbackPercent { get; set; }
    [JsonPropertyName("discount_now")] public double DiscountNow { get; set; }
    [JsonPropertyName("discount_reason")] public string DiscountReason { get; set; } = "";
}

public class OffersResult
{
    [JsonPropertyName("offers")] public List<Offer> Offers { get; set; } = new();
    [JsonPropertyName("level")] public LevelInfo? Level { get; set; }
}

public class ClientInfo
{
    [JsonPropertyName("id")] public long Id { get; set; }
    [JsonPropertyName("name")] public string Name { get; set; } = "";
    [JsonPropertyName("phone")] public string Phone { get; set; } = "";
    [JsonPropertyName("balance")] public double Balance { get; set; }
    [JsonPropertyName("bonus_points")] public long BonusPoints { get; set; }
    [JsonPropertyName("discount_percent")] public double DiscountPercent { get; set; }
}

public class ClientLoginResult
{
    public ClientInfo Client { get; set; } = new();
    public bool SessionStarted { get; set; }
    public string Message { get; set; } = "";
}

public class ProductInfo
{
    [JsonPropertyName("id")] public long Id { get; set; }
    [JsonPropertyName("name")] public string Name { get; set; } = "";
    [JsonPropertyName("category")] public string Category { get; set; } = "";
    [JsonPropertyName("price")] public double Price { get; set; }
    [JsonPropertyName("stock")] public long Stock { get; set; }
}

public class PendingMessage
{
    [JsonPropertyName("id")] public long Id { get; set; }
    [JsonPropertyName("message")] public string Message { get; set; } = "";
}

public class AnnouncementInfo
{
    [JsonPropertyName("title")] public string Title { get; set; } = "";
    [JsonPropertyName("text")] public string Text { get; set; } = "";
}

public class DiskInfo
{
    [JsonPropertyName("name")] public string Name { get; set; } = "";
    [JsonPropertyName("total")] public long Total { get; set; }
    [JsonPropertyName("free")] public long Free { get; set; }
}

public class HardwareReport
{
    [JsonPropertyName("cpu")] public string Cpu { get; set; } = "";
    [JsonPropertyName("ram")] public string Ram { get; set; } = "";
    [JsonPropertyName("gpu")] public string Gpu { get; set; } = "";
    [JsonPropertyName("disks")] public List<DiskInfo> Disks { get; set; } = new();
    [JsonPropertyName("shell_ok")] public bool ShellOk { get; set; } = true;
    [JsonPropertyName("mac")] public string Mac { get; set; } = ""; // для включения по сети
    /// <summary>Итог настройки Windows от службы (null — служба ещё не проверяла).</summary>
    [JsonPropertyName("windows")] public WindowsState Windows { get; set; }
}
