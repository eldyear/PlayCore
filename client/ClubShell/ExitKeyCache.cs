using System;
using System.IO;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

namespace Club.Shell;

/// <summary>
/// Пароль администратора, которым уже выходили в Windows на этом ПК, — чтобы выйти и без связи с сервером.
/// Хранится не сам пароль, а PBKDF2-хеш с солью; запись живёт 60 дней. Если сервер позже отклонит этот пароль
/// (его сменили), запись удаляется.
/// </summary>
public static class ExitKeyCache
{
    private const int Iterations = 400_000;
    private static readonly TimeSpan Lifetime = TimeSpan.FromDays(60);

    private static string FilePath => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Vexel", "exit.key");

    private record Entry(string Salt, string Hash, DateTime Saved);

    public static void Remember(string password)
    {
        try
        {
            var salt = RandomNumberGenerator.GetBytes(16);
            var e = new Entry(Convert.ToBase64String(salt), Convert.ToBase64String(Derive(password, salt)), DateTime.UtcNow);
            Directory.CreateDirectory(Path.GetDirectoryName(FilePath)!);
            File.WriteAllText(FilePath, JsonSerializer.Serialize(e));
        }
        catch (Exception ex) { Log.Write("пароль выхода: не сохранён: " + ex.Message); }
    }

    public static bool Matches(string password)
    {
        try
        {
            if (!File.Exists(FilePath)) return false;
            var e = JsonSerializer.Deserialize<Entry>(File.ReadAllText(FilePath));
            if (e == null || DateTime.UtcNow - e.Saved > Lifetime) { Forget(); return false; }
            var hash = Derive(password, Convert.FromBase64String(e.Salt));
            return CryptographicOperations.FixedTimeEquals(hash, Convert.FromBase64String(e.Hash));
        }
        catch { return false; }
    }

    public static void Forget()
    {
        try { File.Delete(FilePath); } catch { }
    }

    private static byte[] Derive(string password, byte[] salt)
    {
        var pw = Encoding.UTF8.GetBytes(password);
        try { return Rfc2898DeriveBytes.Pbkdf2(pw, salt, Iterations, HashAlgorithmName.SHA256, 32); }
        catch (CryptographicException) { return Pbkdf2Managed(pw, salt); } // нет системного PBKDF2 (старые сборки, Wine)
    }

    /// <summary>PBKDF2-HMAC-SHA256, один блок (32 байта) — тот же результат, что у системной функции.</summary>
    private static byte[] Pbkdf2Managed(byte[] pw, byte[] salt)
    {
        using var hmac = new HMACSHA256(pw);
        var block = new byte[salt.Length + 4];
        salt.CopyTo(block, 0);
        block[^1] = 1;
        var u = hmac.ComputeHash(block);
        var t = (byte[])u.Clone();
        for (var i = 1; i < Iterations; i++)
        {
            u = hmac.ComputeHash(u);
            for (var j = 0; j < t.Length; j++) t[j] ^= u[j];
        }
        return t;
    }
}
