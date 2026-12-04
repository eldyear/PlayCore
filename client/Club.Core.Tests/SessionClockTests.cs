using System.Net;
using System.Net.Http;
using Club.Core;
using Xunit;

public class SessionClockTests
{
    private static AgentStatus Playing(long seconds) => new() { Locked = false, RemainingSeconds = seconds, ServerTime = 1000, SessionStartedAt = 400 };

    [Fact]
    public void LockedUntilServerAnswers() => Assert.False(new SessionClock().CanPlay(0));

    [Fact]
    public void OfflineSessionEndsOnTime()
    {
        var c = new SessionClock();
        c.Update(Playing(60), 5_000);
        Assert.True(c.CanPlay(64_000));
        Assert.Equal(1, c.Remaining(64_000));
        Assert.False(c.CanPlay(65_000)); // кабель выдернут — время всё равно вышло
    }

    [Fact]
    public void StaysLockedOffline()
    {
        var c = new SessionClock();
        c.Update(new AgentStatus { Locked = true, RemainingSeconds = 500 }, 0); // пауза
        Assert.False(c.CanPlay(1_000));
    }

    [Fact]
    public void ElapsedUsesServerClock()
    {
        var c = new SessionClock();
        c.Update(Playing(60), 0);
        Assert.Equal(610, c.Elapsed(10_000));
    }

    private class Fake : HttpMessageHandler
    {
        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage r, CancellationToken t) =>
            Task.FromResult(new HttpResponseMessage(HttpStatusCode.Unauthorized) { Content = new StringContent("{\"error\":\"Неверный логин или пароль\"}") });
    }

    [Fact]
    public async Task ServerErrorTextReachesPlayer()
    {
        var client = new ServerClient(new AgentConfig { ServerUrl = "http://x" }, new HttpClient(new Fake()));
        var ex = await Assert.ThrowsAsync<HttpRequestException>(() => client.ClientLoginAsync("a", "b"));
        Assert.Equal("Неверный логин или пароль", ex.Message);
        Assert.Equal("Неверный логин или пароль", await client.ExitAuthAsync("x"));
    }
}
