namespace Club.Core;

/// <summary>
/// Решает, когда закрыть игры прошлого гостя: через N минут после конца времени (N задаёт сервер)
/// или сразу, если за ПК сел другой. На паузе, в Windows и без связи ничего не закрывает.
/// </summary>
public class GameCloser
{
    private long _session, _client; // кто играл последним
    private long _idleAt = -1;      // с какого момента ПК стоит без сеанса, мс
    private bool _dirty;            // после игры ещё не закрывали

    /// <summary>Вызывать при каждом ответе сервера. true — пора закрыть игры.</summary>
    public bool Check(AgentStatus s, long nowMs)
    {
        if (s.CloseGamesMinutes <= 0) { _dirty = false; _session = 0; _idleAt = -1; return false; }
        if (s.Paused) { _idleAt = -1; return false; }

        if (!s.Locked && s.SessionId > 0)
        {
            // тот же гость докупил время или создал аккаунт — игра его, не трогаем
            var other = _dirty && s.SessionId != _session && s.ClientId != _client;
            (_session, _client, _idleAt, _dirty) = (s.SessionId, s.ClientId, -1, true);
            return other;
        }

        if (!_dirty) return false;
        if (_idleAt < 0) _idleAt = nowMs;
        if (nowMs - _idleAt < s.CloseGamesMinutes * 60_000) return false;
        _dirty = false;
        return true;
    }
}
