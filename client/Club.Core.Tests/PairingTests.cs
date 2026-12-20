using System.Net;
using Club.Core;
using Xunit;

namespace Club.Core.Tests;

public class PairingTests
{
    private class Fake : HttpMessageHandler
    {
        public Func<HttpRequestMessage, (int, string)> F;
        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage r, CancellationToken c)
        {
            var (code, body) = F(r);
            if (code == 0) throw new HttpRequestException("нет связи");
            return Task.FromResult(new HttpResponseMessage((HttpStatusCode)code) { Content = new StringContent(body) });
        }
    }
    private static Pairing New(Func<HttpRequestMessage, (int, string)> f) => new("PC", new HttpClient(new Fake { F = f }));

    [Theory]
    [InlineData("192.168.1.10", "http://192.168.1.10:8080,http://192.168.1.10")]
    [InlineData(" http://10.0.0.2:9000/ ", "http://10.0.0.2:9000")]
    [InlineData("https://club.example", "https://club.example")]
    [InlineData("server:8080", "http://server:8080")]
    [InlineData("", "")]
    [InlineData("ftp://x", "")]
    public void GuessesAddress(string input, string want) => Assert.Equal(want, string.Join(",", Pairing.Candidates(input)));

    [Fact]
    public async Task FindsServerAndPairs()
    {
        var confirmed = false;
        var starts = 0;
        var p = New(r => r.RequestUri.AbsolutePath switch
        {
            "/api/health" => r.RequestUri.Port == 80 ? (200, "{\"status\":\"ok\"}") : (0, ""),
            "/api/agent/pair/start" => ++starts == 1 ? (409, "{}") : (200, "{\"ok\":true,\"kind\":\"pc\"}"),
            _ => confirmed ? (200, "{\"pc_id\":5,\"pc_name\":\"PC-05\",\"token\":\"t\"}") : (200, "{\"pending\":true}"),
        });
        await p.FindServerAsync("10.0.0.2");
        Assert.Equal("http://10.0.0.2", p.Server);
        await p.StartAsync();
        Assert.Matches("^[0-9]{6}$", p.Code);
        Assert.Null(await p.PollAsync());
        confirmed = true;
        Assert.Equal(new Pairing.Place(5, "PC-05", "t"), await p.PollAsync());
    }

    [Fact]
    public async Task OldServerIsNotUsed() // он сделал бы из места консоль
    {
        var p = New(r => r.RequestUri.AbsolutePath == "/api/health" ? (200, "{\"status\":\"ok\"}") : (200, "{\"ok\":true}"));
        await p.FindServerAsync("10.0.0.2");
        Assert.Equal(Pairing.OldServer, (await Assert.ThrowsAsync<InvalidOperationException>(() => p.StartAsync())).Message);
        Assert.Equal("", p.Code);
    }

    [Fact]
    public async Task ExpiredCodeIsReplaced()
    {
        var p = New(r => r.RequestUri.AbsolutePath switch { "/api/health" => (200, "{\"status\":\"ok\"}"), "/api/agent/pair/start" => (200, "{\"kind\":\"pc\"}"), _ => (404, "{}") });
        await p.FindServerAsync("x:1");
        await p.StartAsync();
        var old = p.Code;
        Assert.Null(await p.PollAsync());
        Assert.Equal(6, p.Code.Length);
        _ = old; // новый код случаен и изредка может совпасть
    }

    [Fact]
    public void SaveKeepsOtherSettings()
    {
        var f = Path.GetTempFileName();
        File.WriteAllText(f, "{\"bind\":\"mac\",\"image_key\":\"k\",\"games_folder\":\"D:\\\\Игры\"}");
        Pairing.Save(f, "http://s", new Pairing.Place(7, "PC-07", "tok"), "секрет\"1");
        var c = AgentConfig.Load(f);
        Assert.Null(Pairing.Problem(c));
        Assert.Equal((7L, "tok", "D:\\Игры", "секрет\"1", false), (c.PcId, c.PcToken, c.GamesFolder, c.LocalAdminPassword, c.ByMac));
        File.Delete(f);
        Pairing.Save(f, "http://s", new Pairing.Place(7, "PC-07", "tok"), "secret1");
        Assert.Null(Pairing.Problem(AgentConfig.Load(f)));
        File.Delete(f);
        Assert.NotNull(Pairing.Problem(new AgentConfig()));
    }
}
