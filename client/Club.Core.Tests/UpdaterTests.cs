using System.IO.Compression;
using System.Net;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using Club.Core;
using Xunit;

namespace Club.Core.Tests;

public class UpdaterTests : IDisposable
{
    private readonly string _root = Path.Combine(Path.GetTempPath(), "vxt-" + Guid.NewGuid().ToString("N"));
    private readonly RSA _key = RSA.Create(2048);
    private string App => Path.Combine(_root, "app");
    private string Beat => Path.Combine(_root, "beat");
    private readonly FakeHost _host = new();
    private readonly FakeServer _server = new();

    public UpdaterTests()
    {
        Put("agent.json", "{\"server_url\":\"http://s\",\"pc_id\":4,\"pc_token\":\"t\"}");
        Put("ClubShell.dll", "old");
        Put("same.dll", "same");
        Put("ru/res.dll", "old-ru");
    }

    public void Dispose() { try { Directory.Delete(_root, true); } catch { } }

    private void Put(string rel, string text)
    {
        var p = Path.Combine(App, rel);
        Directory.CreateDirectory(Path.GetDirectoryName(p));
        File.WriteAllText(p, text);
    }
    private string Get(string rel) => File.ReadAllText(Path.Combine(App, rel));

    private byte[] Package(string version, string kind = "launcher", RSA key = null)
    {
        var ms = new MemoryStream();
        using (var z = new ZipArchive(ms, ZipArchiveMode.Create, true))
            foreach (var (n, t) in new[] { ("ClubShell.dll", "new"), ("same.dll", "same"), ("ru/res.dll", "new-ru"), ("extra/added.dll", "add"), ("agent.json", "ЧУЖОЙ") })
                using (var w = new StreamWriter(z.CreateEntry(n).Open())) w.Write(t);
        var zip = ms.ToArray();
        var head = JsonSerializer.SerializeToUtf8Bytes(new { format = "vexel1", kind, version, sha256 = Convert.ToHexString(SHA256.HashData(zip)).ToLowerInvariant(), size = zip.Length });
        var sig = (key ?? _key).SignData(head, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1);
        return head.Concat("\n"u8.ToArray()).Concat(Encoding.ASCII.GetBytes(Convert.ToBase64String(sig) + "\n")).Concat(zip).ToArray();
    }

    private Updater New() => new(App, _host, new HttpClient(_server))
    {
        PublicKey = _key.ExportSubjectPublicKeyInfoPem(),
        Heartbeat = Beat,
        Stable = TimeSpan.FromMilliseconds(100),
        Deadline = TimeSpan.FromMilliseconds(500),
        Step = TimeSpan.FromMilliseconds(10),
    };

    private void AssertOld()
    {
        Assert.Equal("old", Get("ClubShell.dll"));
        Assert.Equal("old-ru", Get("ru/res.dll"));
        Assert.False(File.Exists(Path.Combine(App, "extra/added.dll")));
        Assert.Contains("http://s", Get("agent.json"));
    }

    [Fact]
    public async Task InstallsAndConfirms()
    {
        _server.Offer("99.0.0", Package("99.0.0"));
        Assert.True(await New().CheckAsync(default));
        Assert.True(_host.Stopped && _host.ServiceRestarts == 1);
        Assert.Equal("new", Get("ClubShell.dll"));
        Assert.Equal("new-ru", Get("ru/res.dll"));
        Assert.Equal("add", Get("extra/added.dll"));
        Assert.Contains("http://s", Get("agent.json")); // настройки ПК из пакета не берём
        Assert.Empty(_server.Results);                   // пока не проверили — не хвалимся

        _host.OnShell = () => File.WriteAllText(Beat, "x|99.0.0|run");
        Assert.False(await New().ResumeAsync(default));
        Assert.Equal(new[] { "99.0.0:" }, _server.Results);
        Assert.Equal("new", Get("ClubShell.dll"));
        Assert.False(Directory.Exists(Path.Combine(App, ".update/old")));
        Assert.False(await New().ResumeAsync(default)); // повторно проверять нечего
    }

    [Theory]
    [InlineData(null)]                // не запустился вовсе
    [InlineData("x|99.0.0|start")]    // окно висит на загрузке
    [InlineData("x|1.0.0|run")]       // живой, но старый
    public async Task RollsBackWhenNewShellIsNotAlive(string beat)
    {
        _server.Offer("99.0.0", Package("99.0.0"));
        Assert.True(await New().CheckAsync(default));
        _host.OnShell = () => { if (beat != null) File.WriteAllText(Beat, beat); };
        Assert.True(await New().ResumeAsync(default));
        AssertOld();
        Assert.Equal(2, _host.ServiceRestarts);

        // прежняя служба: сначала докладывает, и только потом снова спрашивает
        _server.Down = true;
        Assert.False(await New().CheckAsync(default));
        Assert.Equal(1, _server.Downloads);
        _server.Down = false;
        _server.Offer("", null);
        Assert.False(await New().CheckAsync(default));
        Assert.StartsWith("99.0.0:новая версия не запустилась", Assert.Single(_server.Results));
    }

    [Fact]
    public async Task PowerLossDuringSwapRestoresOldFiles()
    {
        _server.Offer("99.0.0", Package("99.0.0"));
        Assert.True(await New().CheckAsync(default));
        // как будто питание пропало после первого файла: второй ещё старый
        var swap = new FileSwap(App);
        var s = swap.Load();
        s.Phase = "swap";
        swap.Save(s);
        File.Delete(Path.Combine(App, "ru/res.dll"));
        File.Move(Path.Combine(App, ".update/old/ru/res.dll"), Path.Combine(App, "ru/res.dll"));
        File.Delete(Path.Combine(App, "extra/added.dll"));
        Assert.True(await New().ResumeAsync(default));
        AssertOld();
    }

    [Fact]
    public async Task RejectsBadPackages()
    {
        using var other = RSA.Create(2048);
        var broken = Package("99.0.0");
        broken[^1] ^= 1;
        var i = 0;
        foreach (var p in new[] { Package("99.0.0", key: other), broken, Package("99.0.0", "server-linux-amd64"), Package("0.0.1"), Encoding.ASCII.GetBytes("<html>") })
        {
            _server.Offer("99.0.0", p); // сервер обещает новую, но решает содержимое подписанного пакета
            Assert.False(await New().CheckAsync(default));
            AssertOld();
            Assert.Equal(++i, _server.Results.Count);
            Assert.False(_server.Results[^1].EndsWith(":"));
        }
        Assert.False(_host.Stopped);
    }

    [Fact]
    public async Task RejectsWhenNewServiceCannotStart()
    {
        _server.Offer("99.0.0", Package("99.0.0"));
        _host.SelfTestOk = false;
        Assert.False(await New().CheckAsync(default));
        AssertOld();
        Assert.False(_host.Stopped);
        Assert.Single(_server.Results);
    }

    [Fact]
    public async Task DoesNotInstallIfSomeoneSatDown()
    {
        _server.Offer("99.0.0", Package("99.0.0"));
        _host.OnSelfTest = () => _server.Offer("", null);
        Assert.False(await New().CheckAsync(default));
        AssertOld();
        Assert.False(_host.Stopped);
        Assert.Empty(_server.Results);
    }

    [Fact]
    public async Task SharedImageIsNeverUpdated()
    {
        Put("agent.json", "{\"server_url\":\"http://s\",\"bind\":\"mac\",\"pc_id\":4,\"pc_token\":\"t\"}");
        _server.Offer("99.0.0", Package("99.0.0"));
        Assert.False(await New().CheckAsync(default));
        Assert.Equal(0, _server.Requests);
    }

    [Fact]
    public void EmbeddedKeyIsUsable()
    {
        using var k = RSA.Create();
        k.ImportFromPem(UpdatePackage.DefaultPublicKey());
        Assert.Equal(3072, k.KeySize);
        Assert.True(AppVersion.Newer("1.10.0", "1.9.0"));
        Assert.False(AppVersion.Newer("1.2.0", "1.2.0"));
    }

    private class FakeHost : Updater.IHost
    {
        public bool Stopped, SelfTestOk = true;
        public int ServiceRestarts;
        public Action OnShell = () => { }, OnSelfTest = () => { };
        public bool RestartShell() { OnShell(); return true; }
        public void StopShell() => Stopped = true;
        public bool SelfTest(string dir) { OnSelfTest(); return SelfTestOk; }
        public void RestartService() => ServiceRestarts++;
        public void Log(string text) { }
    }

    private class FakeServer : HttpMessageHandler
    {
        private string _version = "";
        private byte[] _file;
        public bool Down;
        public int Downloads, Requests;
        public List<string> Results = new();
        public void Offer(string version, byte[] file) { _version = version; _file = file; }

        protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage r, CancellationToken c)
        {
            Requests++;
            if (Down) throw new HttpRequestException("нет связи");
            Assert.Equal("t", r.Headers.GetValues("X-PC-Token").Single());
            var path = r.RequestUri.AbsolutePath;
            HttpContent body;
            if (path == "/agent/update/4/file") { Downloads++; body = new ByteArrayContent(_file); }
            else if (path == "/agent/update/4/result")
            {
                using var d = JsonDocument.Parse(await r.Content.ReadAsStringAsync(c));
                Results.Add(d.RootElement.GetProperty("version").GetString() + ":" + d.RootElement.GetProperty("error").GetString());
                body = new StringContent("{}");
            }
            else body = new StringContent(JsonSerializer.Serialize(new { version = _version }));
            return new HttpResponseMessage(HttpStatusCode.OK) { Content = body };
        }
    }
}
