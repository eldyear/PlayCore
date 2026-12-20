using System.IO.Compression;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

namespace Club.Core;

/// <summary>Версия Vexel: одна на все части лаунчера.</summary>
public static class AppVersion
{
    public static string Current { get; } = typeof(AppVersion).Assembly.GetName().Version?.ToString(3) ?? "0.0.0";

    public static bool Newer(string a, string b) =>
        Version.TryParse(a, out var x) && (!Version.TryParse(b, out var y) || x > y);
}

/// <summary>
/// Подписанный пакет .vxu: строка JSON, строка подписи, дальше zip. Формат описан в vxpkg/vxpkg.go.
/// Серверу мы не верим на слово: служба работает от SYSTEM, поэтому подпись проверяется здесь.
/// </summary>
public static class UpdatePackage
{
    private static readonly byte[] LauncherFormat = Encoding.UTF8.GetBytes("vexel1");

    public static string DefaultPublicKey()
    {
        using var s = Assembly.GetExecutingAssembly().GetManifestResourceStream("update-pub.pem");
        using var r = new StreamReader(s);
        return r.ReadToEnd();
    }

    /// <summary>Проверяет пакет и распаковывает его в пустую папку. Возвращает версию; при любой ошибке — исключение.</summary>
    public static string Extract(string package, string dir, string publicKeyPem)
    {
        using var f = File.OpenRead(package);
        var head = ReadLine(f);
        var sig = Convert.FromBase64String(Encoding.ASCII.GetString(ReadLine(f)));
        using (var key = RSA.Create())
        {
            key.ImportFromPem(publicKeyPem);
            if (!key.VerifyData(head, sig, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1))
                throw new InvalidDataException("подпись пакета не подходит");
        }
        using var doc = JsonDocument.Parse(head);
        var h = doc.RootElement;
        if (!h.GetProperty("format").ValueEquals(LauncherFormat) || h.GetProperty("kind").GetString() != "launcher")
            throw new InvalidDataException("это не пакет лаунчера");

        var start = f.Position;
        if (f.Length - start != h.GetProperty("size").GetInt64() ||
            Convert.ToHexString(SHA256.HashData(f)).ToLowerInvariant() != h.GetProperty("sha256").GetString())
            throw new InvalidDataException("пакет повреждён");

        f.Position = start;
        if (Directory.Exists(dir)) Directory.Delete(dir, true);
        Directory.CreateDirectory(dir);
        using var zip = new ZipArchive(new Tail(f, start), ZipArchiveMode.Read);
        zip.ExtractToDirectory(dir); // пути за пределы папки .NET отклоняет сам
        return h.GetProperty("version").GetString();
    }

    private static byte[] ReadLine(Stream s)
    {
        var buf = new List<byte>();
        for (int b; (b = s.ReadByte()) != '\n'; buf.Add((byte)b))
            if (b < 0 || buf.Count > 4096) throw new InvalidDataException("это не пакет обновления");
        return buf.ToArray();
    }

    /// <summary>Поток «с этого места и до конца»: zip хранит смещения от своего начала.</summary>
    private sealed class Tail : Stream
    {
        private readonly Stream _s;
        private readonly long _start;
        public Tail(Stream s, long start) { _s = s; _start = start; }
        public override bool CanRead => true;
        public override bool CanSeek => true;
        public override bool CanWrite => false;
        public override long Length => _s.Length - _start;
        public override long Position { get => _s.Position - _start; set => _s.Position = value + _start; }
        public override int Read(byte[] b, int o, int c) => _s.Read(b, o, c);
        public override long Seek(long o, SeekOrigin origin) =>
            Position = origin switch { SeekOrigin.Begin => o, SeekOrigin.Current => Position + o, _ => Length + o };
        public override void Flush() { }
        public override void SetLength(long v) => throw new NotSupportedException();
        public override void Write(byte[] b, int o, int c) => throw new NotSupportedException();
    }
}
