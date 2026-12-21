using Avalonia;
using System;
using System.Linq;
using System.Threading;

namespace Fetchly;

sealed class Program
{
    /// <summary>Started with --background (by the browser extension's host, for a download the
    /// browser handed over): the main window stays hidden, only the download dialog shows.</summary>
    public static bool StartHidden { get; private set; }

    /// <summary>Set by a second start of Fetchly: show the main window of this one.</summary>
    public static EventWaitHandle? ShowRequest { get; private set; }

    // One Fetchly per user session: two would fight over the engine's ports and the download list.
    private static Mutex? _single;
    private const string SingleName = @"Local\Fetchly.App";
    private const string ShowName = @"Local\Fetchly.Show";

    // Initialization code. Don't use any Avalonia, third-party APIs or any
    // SynchronizationContext-reliant code before AppMain is called: things aren't initialized
    // yet and stuff might break.
    [STAThread]
    public static void Main(string[] args)
    {
        StartHidden = args.Contains("--background", StringComparer.OrdinalIgnoreCase);
        _single = new Mutex(true, SingleName, out var first);
        if (!first)
        {
            // Fetchly runs already (perhaps hidden, in the tray): show it instead. A background
            // start (the browser's) has nothing to show: the running one gets the download itself.
            if (!StartHidden)
                try { EventWaitHandle.OpenExisting(ShowName).Set(); } catch (WaitHandleCannotBeOpenedException) { }
            return;
        }
        ShowRequest = new EventWaitHandle(false, EventResetMode.AutoReset, ShowName);
        BuildAvaloniaApp().StartWithClassicDesktopLifetime(args);
        GC.KeepAlive(_single);
    }

    // Avalonia configuration, don't remove; also used by visual designer.
    public static AppBuilder BuildAvaloniaApp()
        => AppBuilder.Configure<App>()
            .UsePlatformDetect()
#if DEBUG
            .WithDeveloperTools()
#endif
            .WithInterFont()
            .LogToTrace();
}
