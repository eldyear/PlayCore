using Club.Core;
using Xunit;

public class GameCloserTests
{
    private const long Min = 60_000;
    private static AgentStatus Play(long session, long client = 0) => new() { SessionId = session, ClientId = client, CloseGamesMinutes = 5, RemainingSeconds = 60 };
    private static AgentStatus Free(long minutes = 5) => new() { Locked = true, CloseGamesMinutes = minutes };

    [Fact]
    public void ClosesOnceAfterDelay()
    {
        var c = new GameCloser();
        Assert.False(c.Check(Free(), 0)); // после включения закрывать нечего
        Assert.False(c.Check(Free(), 10 * Min));
        c.Check(Play(1), 11 * Min);
        Assert.False(c.Check(Free(), 12 * Min));
        Assert.False(c.Check(Free(), 17 * Min - 1));
        Assert.True(c.Check(Free(), 17 * Min));
        Assert.False(c.Check(Free(), 30 * Min));
        Assert.False(c.Check(Play(2, 7), 31 * Min)); // уже закрыто
    }

    [Fact]
    public void ClosesForAnotherPlayerOnly()
    {
        var c = new GameCloser();
        c.Check(Play(1), 0);
        c.Check(Free(), Min);
        Assert.False(c.Check(Play(2), 2 * Min)); // гость доплатил — играет дальше
        c.Check(Free(), 3 * Min);
        Assert.True(c.Check(Play(3, 7), 4 * Min)); // вошёл клиент
        Assert.False(c.Check(Play(3, 7), 4 * Min));
        Assert.False(c.Check(Play(4, 7), 5 * Min)); // тот же клиент купил пакет
    }

    [Fact]
    public void KeepsGamesOnPauseRegistrationAndWhenOff()
    {
        var c = new GameCloser();
        c.Check(Play(1), 0);
        var pause = new AgentStatus { Locked = true, Paused = true, SessionId = 1, CloseGamesMinutes = 5 };
        Assert.False(c.Check(pause, 60 * Min));
        Assert.False(c.Check(Play(1, 9), 61 * Min)); // гость создал аккаунт посреди сеанса
        c.Check(Free(0), 62 * Min);
        Assert.False(c.Check(Free(0), 90 * Min)); // выключено в настройках
    }
}
