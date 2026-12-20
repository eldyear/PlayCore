namespace Club.Core;

/// <summary>Признак жизни лаунчера для службы-сторожа: время изменения файла, внутри — версия и «запустился полностью».</summary>
public static class Heartbeat
{
    /// <summary>%TEMP% у лаунчера (пользователь) и службы (SYSTEM) разный, поэтому — общий Public\Documents.</summary>
    public static string DefaultPath()
    {
        var dir = Environment.GetFolderPath(Environment.SpecialFolder.CommonDocuments);
        if (string.IsNullOrEmpty(dir)) dir = Path.GetTempPath();
        return Path.Combine(dir, "gcagent.heartbeat");
    }

    public static void Write(string path, bool started)
    {
        try { File.WriteAllText(path, DateTime.Now.ToString("O") + "|" + AppVersion.Current + "|" + (started ? "run" : "start")); }
        catch { }
    }

    public static bool Fresh(string path, double seconds) =>
        File.Exists(path) && (DateTime.UtcNow - File.GetLastWriteTimeUtc(path)).TotalSeconds <= seconds;

    /// <summary>Лаунчер именно этой версии полностью запустился и жив.</summary>
    public static bool Running(string path, string version)
    {
        try
        {
            if (!Fresh(path, 5)) return false;
            using var f = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
            var p = new StreamReader(f).ReadToEnd().Split('|');
            return p.Length == 3 && p[1] == version && p[2] == "run";
        }
        catch { return false; }
    }
}
