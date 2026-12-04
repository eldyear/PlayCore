namespace Club.Core;

/// <summary>
/// Решает, можно ли играть прямо сейчас. Время считается по монотонным часам, поэтому
/// ни перевод часов Windows, ни выдернутый сетевой кабель не дают бесплатного времени:
/// без связи сеанс доигрывается до оплаченного конца и ПК блокируется.
/// </summary>
public class SessionClock
{
    private AgentStatus _status;
    private long _at; // момент получения статуса, мс

    public void Update(AgentStatus status, long nowMs)
    {
        _status = status;
        _at = nowMs;
    }

    public long Remaining(long nowMs) =>
        _status == null || _status.Locked ? 0 : Math.Max(0, _status.RemainingSeconds - (nowMs - _at) / 1000);

    /// <summary>Сколько уже сыграно (для открытого тарифа), по часам сервера.</summary>
    public long Elapsed(long nowMs) =>
        _status == null || _status.SessionStartedAt <= 0 ? 0
            : Math.Max(0, _status.ServerTime - _status.SessionStartedAt + (nowMs - _at) / 1000);

    public bool CanPlay(long nowMs) => Remaining(nowMs) > 0;
}
