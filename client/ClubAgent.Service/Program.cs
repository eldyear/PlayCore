using Club.Agent.Service;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;

// пробный запуск перед обновлением: среда .NET и все сборки на месте
if (args.Contains("--selftest"))
{
    _ = new Club.Core.Updater(AppContext.BaseDirectory, null);
    return 42;
}

var builder = Host.CreateApplicationBuilder(args);
builder.Services.AddWindowsService(options =>
{
    options.ServiceName = "GCAgentWatchdog";
});
builder.Services.AddHostedService<WatchdogWorker>();

var host = builder.Build();
await host.RunAsync();
return 0;
