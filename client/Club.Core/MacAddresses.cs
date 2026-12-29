using System.Net.NetworkInformation;

namespace Club.Core;

/// <summary>
/// MAC-адреса настоящих сетевых карт этого ПК. Виртуальные адаптеры (VPN, VirtualBox, Hyper-V) не годятся:
/// в общем образе их MAC может быть одинаковым у всех машин.
/// </summary>
public static class MacAddresses
{
    public record Nic(string Mac, string Description, bool Up, bool Gateway, bool Ethernet);

    private static readonly string[] Virtual =
    {
        "virtual", "vpn", "tap-", "wintun", "wireguard", "tailscale", "zerotier", "hamachi", "radmin",
        "hyper-v", "vmware", "virtualbox", "loopback", "bluetooth", "wi-fi direct", "npcap", "tunnel"
    };

    public static bool IsVirtual(string description) =>
        Virtual.Any(v => (description ?? "").Contains(v, StringComparison.OrdinalIgnoreCase));

    public static List<string> Current() => Pick(All());

    /// <summary>MAC проводной карты — для включения по сети (Wi-Fi так не включить). Пусто, если её нет.</summary>
    public static string ForWake() => Pick(All().Where(n => n.Ethernet)).FirstOrDefault() ?? "";

    private static List<Nic> All()
    {
        var list = new List<Nic>();
        foreach (var n in NetworkInterface.GetAllNetworkInterfaces())
        {
            try
            {
                if (n.NetworkInterfaceType is not (NetworkInterfaceType.Ethernet or NetworkInterfaceType.GigabitEthernet
                    or NetworkInterfaceType.FastEthernetT or NetworkInterfaceType.Wireless80211)) continue;
                list.Add(new Nic(n.GetPhysicalAddress().ToString(), n.Description + " " + n.Name,
                    n.OperationalStatus == OperationalStatus.Up, n.GetIPProperties().GatewayAddresses.Count > 0,
                    n.NetworkInterfaceType != NetworkInterfaceType.Wireless80211));
            }
            catch { } // адаптер исчез, пока читали
        }
        return list;
    }

    /// <summary>Первой идёт карта, через которую ПК сейчас в сети: её MAC увидит администратор.</summary>
    public static List<string> Pick(IEnumerable<Nic> nics) => nics
        .Where(n => n.Mac.Length == 12 && n.Mac != "000000000000")
        .Where(n => !IsVirtual(n.Description))
        .OrderByDescending(n => n.Up && n.Gateway).ThenByDescending(n => n.Up).ThenByDescending(n => n.Ethernet)
        .ThenBy(n => n.Mac, StringComparer.Ordinal)
        .Select(n => string.Join(":", Enumerable.Range(0, 6).Select(i => n.Mac.Substring(i * 2, 2).ToUpperInvariant())))
        .Distinct().ToList();
}
