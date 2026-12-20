using System.Net;
using Club.Core;
using Xunit;

namespace Club.Core.Tests;

public class MacBindTests
{
    private static MacAddresses.Nic Nic(string mac, string d, bool up = true, bool gw = false, bool eth = true) => new(mac, d, up, gw, eth);

    [Fact]
    public void PicksRealAdapterFirstAndSkipsVirtual()
    {
        var r = MacAddresses.Pick(new[]
        {
            Nic("0A0027000000", "VirtualBox Host-Only Ethernet Adapter", gw: true),
            Nic("112233445566", "Intel Wi-Fi 6", eth: false),
            Nic("000000000000", "Realtek broken"),
            Nic("a4a9302e38ca", "Realtek PCIe GbE", gw: true),
            Nic("020000000001", "Tailscale Tunnel"),
        });
        Assert.Equal(new[] { "A4:A9:30:2E:38:CA", "11:22:33:44:55:66" }, r);
    }

    [Fact]
    public void SharedImageIgnoresIdentityFromFile()
    {
        var p = Path.GetTempFileName();
        File.WriteAllText(p, "{\"bind\":\"mac\",\"pc_id\":4,\"pc_token\":\"x\"}");
        Assert.True(AgentConfig.Load(p).NeedsIdentity);
        File.WriteAllText(p, "{\"pc_id\":4,\"pc_token\":\"x\"}");
        Assert.False(AgentConfig.Load(p).NeedsIdentity);
        File.Delete(p);
    }

    private class Fake : HttpMessageHandler
    {
        public string Body;
        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage r, CancellationToken c) =>
            Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK) { Content = new StringContent(Body) });
    }

    [Fact]
    public async Task IdentifyFillsConfigOnlyWhenKnown()
    {
        var cfg = new AgentConfig { ServerUrl = "http://s", Bind = "mac" };
        var fake = new Fake { Body = "{\"pending\":true,\"mac\":\"AA:BB:CC:DD:EE:FE\"}" };
        var client = new ServerClient(cfg, new HttpClient(fake));
        Assert.Equal("AA:BB:CC:DD:EE:FE", await client.IdentifyAsync(new[] { "AA:BB:CC:DD:EE:FE" }, "h"));
        Assert.True(cfg.NeedsIdentity);
        fake.Body = "{\"pc_id\":7,\"pc_name\":\"PC-07\",\"token\":\"t\"}";
        Assert.Null(await client.IdentifyAsync(new[] { "AA:BB:CC:DD:EE:FE" }, "h"));
        Assert.False(cfg.NeedsIdentity);
        Assert.Equal(7, cfg.PcId);
    }
}
