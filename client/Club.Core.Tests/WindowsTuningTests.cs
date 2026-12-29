using Club.Core;
using Xunit;

public class WindowsTuningTests
{
    private static HashSet<string> Set(params string[] k) => new(k, StringComparer.OrdinalIgnoreCase);

    [Fact]
    public void PlanTurnsOffOnlyWhatDriverHas()
    {
        // Realtek: EEE и Green Ethernet включены, пробуждение выключено; ключей Intel у карты нет
        var plan = WindowsTuning.PlanNic(Set("*EEE", "EnableGreenEthernet", "*WakeOnMagicPacket", "S5WakeOnLan", "*SpeedDuplex"),
            new Dictionary<string, string> { ["*EEE"] = "1", ["EnableGreenEthernet"] = "1", ["*WakeOnMagicPacket"] = "0", ["S5WakeOnLan"] = "1", ["*SpeedDuplex"] = "0" });
        Assert.Equal(new[] { "*EEE:0", "EnableGreenEthernet:0", "*WakeOnMagicPacket:1" }, plan.Select(c => c.Key + ":" + c.Value));
    }

    [Fact]
    public void PlanEmptyWhenAlreadyTuned()
    {
        var plan = WindowsTuning.PlanNic(Set("*EEE", "*WakeOnMagicPacket"),
            new Dictionary<string, string> { ["*EEE"] = "0", ["*WakeOnMagicPacket"] = "1" });
        Assert.Empty(plan);
    }

    [Fact]
    public void PlanWithInboxDriverChangesNothing()
    {
        // стандартный драйвер Windows: настроек энергосбережения нет вовсе
        Assert.Empty(WindowsTuning.PlanNic(Set("*FlowControl", "*JumboPacket"), new Dictionary<string, string>()));
    }

    [Fact]
    public void AspmParsedFromPowercfg()
    {
        const string ru = "GUID подгруппы: 501a4d13  (PCI Express)\r\n  GUID параметра питания: ee12f906  (Управление питанием состояния связи)\r\n"
                          + "    Возможный индекс параметра: 000\r\n  Текущий индекс параметра питания от сети переменного тока: 0x00000002\r\n"
                          + "  Текущий индекс параметра питания от сети постоянного тока: 0x00000000\r\n";
        Assert.Equal(2, WindowsTuning.ParseAspm(ru));
        Assert.Equal(0, WindowsTuning.ParseAspm("Current AC Power Setting Index: 0x00000000"));
        Assert.Null(WindowsTuning.ParseAspm("ошибка"));
    }

    [Fact]
    public void InboxDriverDetected()
    {
        Assert.True(WindowsTuning.InboxDriver("Microsoft", "Realtek PCIe GbE Family Controller"));
        Assert.False(WindowsTuning.InboxDriver("Realtek", "Realtek PCIe GbE Family Controller"));
        Assert.False(WindowsTuning.InboxDriver("Microsoft", "Microsoft Hyper-V Network Adapter"));
    }

    [Fact]
    public void RebootPendingUntilRestart()
    {
        var prev = new WindowsState { Reboot = true, BootAt = 1000 };
        Assert.True(WindowsTuning.StillPending(prev, 1030));    // служба перезапустилась (обновление), ПК — нет
        Assert.False(WindowsTuning.StillPending(prev, 90000));  // ПК перезагрузили
        Assert.False(WindowsTuning.StillPending(null, 1000));
    }

    [Fact]
    public void VirtualAdaptersSkipped()
    {
        Assert.True(MacAddresses.IsVirtual("Famatech Radmin VPN Ethernet Adapter"));
        Assert.False(MacAddresses.IsVirtual("Realtek PCIe GbE Family Controller"));
    }
}

public class WindowsTuningModeTests
{
    [Fact]
    public void PanelSwitchSetsMarker()
    {
        var dir = Directory.CreateTempSubdirectory().FullName;
        var marker = Path.Combine(dir, WindowsTuning.OffMarker);
        Assert.False(WindowsTuning.SetMode(dir, ""));    // в панели не трогали — как при установке
        Assert.False(WindowsTuning.SetMode(dir, null));  // старый сервер
        Assert.True(WindowsTuning.SetMode(dir, "off"));
        Assert.True(File.Exists(marker));
        Assert.False(WindowsTuning.SetMode(dir, "off")); // уже выключено
        Assert.True(WindowsTuning.SetMode(dir, "on"));
        Assert.False(File.Exists(marker));
        Assert.False(WindowsTuning.SetMode(dir, "on"));
        Directory.Delete(dir, true);
    }
}
