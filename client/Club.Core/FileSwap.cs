using System.Security.Cryptography;
using System.Text.Json;

namespace Club.Core;

/// <summary>
/// Замена файлов лаунчера с возможностью вернуть прежние. Windows не даёт перезаписать запущенный exe или dll,
/// но переименовать — даёт, поэтому старые файлы уходят в .update/old, а новые встают на их место.
/// Меняются только отличающиеся файлы (среда .NET обычно та же), так что подмена занимает доли секунды.
/// План пишется на диск до первой замены: если выключат питание, служба при запуске вернёт прежнюю версию.
/// </summary>
public class FileSwap
{
    public class State
    {
        public string Phase { get; set; } = "";    // swap — идёт замена, verify — проверяем запуск, failed — вернули прежнюю
        public string Version { get; set; } = "";
        public string Error { get; set; } = "";
        public List<string> Replaced { get; set; } = new();
        public List<string> Added { get; set; } = new();
    }

    private readonly string _app;
    public string Work { get; }
    public string New => Path.Combine(Work, "new");
    private string Old => Path.Combine(Work, "old");
    private string StatePath => Path.Combine(Work, "state.json");

    public FileSwap(string appDir)
    {
        _app = appDir;
        Work = Path.Combine(appDir, ".update");
    }

    public State Load()
    {
        try { return JsonSerializer.Deserialize<State>(File.ReadAllText(StatePath)) ?? new State(); }
        catch { return new State(); }
    }

    public void Save(State s)
    {
        Directory.CreateDirectory(Work);
        var tmp = StatePath + ".tmp";
        using (var f = new FileStream(tmp, FileMode.Create))
        {
            JsonSerializer.Serialize(f, s);
            f.Flush(true); // запись должна пережить отключение питания
        }
        File.Move(tmp, StatePath, true);
    }

    /// <summary>Убрать за собой. Файлы, которые ещё заняты, удалятся в следующий раз.</summary>
    public void Clear()
    {
        try { File.Delete(StatePath); } catch { }
        foreach (var d in new[] { New, Old })
            try { if (Directory.Exists(d)) Directory.Delete(d, true); } catch { }
    }

    /// <summary>Что поменяется. Настройки ПК не трогаем, даже если они попали в пакет.</summary>
    public State Plan(string version)
    {
        var s = new State { Phase = "swap", Version = version };
        foreach (var f in Directory.EnumerateFiles(New, "*", SearchOption.AllDirectories))
        {
            var rel = Path.GetRelativePath(New, f);
            if (rel.Equals("agent.json", StringComparison.OrdinalIgnoreCase)) continue;
            var cur = Path.Combine(_app, rel);
            if (!File.Exists(cur)) s.Added.Add(rel);
            else if (!Same(f, cur)) s.Replaced.Add(rel);
        }
        return s;
    }

    public void Apply(State s)
    {
        if (Directory.Exists(Old)) Directory.Delete(Old, true);
        Save(s);
        foreach (var rel in s.Replaced)
        {
            Move(Path.Combine(_app, rel), Path.Combine(Old, rel));
            Move(Path.Combine(New, rel), Path.Combine(_app, rel));
        }
        foreach (var rel in s.Added) Move(Path.Combine(New, rel), Path.Combine(_app, rel));
        s.Phase = "verify";
        Save(s);
    }

    /// <summary>Вернуть прежние файлы. Можно вызывать и после замены, оборванной на середине, и повторно.</summary>
    public void Rollback(State s, string error)
    {
        var junk = Path.Combine(Work, "bad-" + Guid.NewGuid().ToString("N")[..8]);
        foreach (var rel in s.Replaced)
        {
            var old = Path.Combine(Old, rel);
            if (!File.Exists(old)) continue; // до этого файла не дошли или уже вернули
            var cur = Path.Combine(_app, rel);
            if (File.Exists(cur)) Move(cur, Path.Combine(junk, rel));
            Move(old, cur);
        }
        foreach (var rel in s.Added)
        {
            var cur = Path.Combine(_app, rel);
            if (File.Exists(cur)) Move(cur, Path.Combine(junk, rel));
        }
        s.Phase = "failed";
        s.Error = error;
        Save(s);
        CleanJunk();
    }

    public void CleanJunk()
    {
        if (!Directory.Exists(Work)) return;
        foreach (var d in Directory.GetDirectories(Work, "bad-*"))
            try { Directory.Delete(d, true); } catch { }
    }

    private static void Move(string from, string to)
    {
        Directory.CreateDirectory(Path.GetDirectoryName(to));
        for (var i = 0; ; i++)
            try { File.Move(from, to); return; }
            catch (IOException) when (i < 10) { Thread.Sleep(300); } // файл мог на миг открыть антивирус
            catch (UnauthorizedAccessException) when (i < 10) { Thread.Sleep(300); }
    }

    private static bool Same(string a, string b)
    {
        if (new FileInfo(a).Length != new FileInfo(b).Length) return false;
        using var x = File.OpenRead(a);
        using var y = File.OpenRead(b);
        return SHA256.HashData(x).AsSpan().SequenceEqual(SHA256.HashData(y));
    }
}
