using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.ApplicationLifetimes;
using Avalonia.Markup.Xaml;
using Fetchly.Bootstrap;
using Fetchly.Service;
using Fetchly.Services;
using Fetchly.ViewModels;
using Fetchly.Views;
using Microsoft.Extensions.DependencyInjection;
using System;

namespace Fetchly;

public partial class App : Application
{
    public static IServiceProvider Services { get; private set; } = null!;
    public static AppManager AppManager { get; private set; } = null!;
    public static DownloadManager Downloads { get; private set; } = null!;
    public override void Initialize()
    {
        AvaloniaXamlLoader.Load(this);
    }

    public override void OnFrameworkInitializationCompleted()
    {
        Services = AppBootstrap.Build();

        if (ApplicationLifetime is IClassicDesktopStyleApplicationLifetime desktop)
        {
            // Loads and applies the saved theme before the window exists, so it opens in the right colours.
            Services.GetService<ThemeManager>();

            // One window, shown at once; it says "Starting the engine…" until StartAsync attaches the live data.
            // Started for a browser download (--background): made but not shown; the dialog shows alone,
            // and the tray icon (or starting Fetchly again) opens the window.
            var vm = Services.GetRequiredService<MainViewModel>();
            var main = new MainWindow { DataContext = vm };
            desktop.ShutdownMode = ShutdownMode.OnMainWindowClose;
            if (Program.StartHidden)
                Avalonia.Threading.Dispatcher.UIThread.Post(() => desktop.MainWindow = main); // after the lifetime would have shown it
            else
                desktop.MainWindow = main;
            AddTrayIcon(desktop);
            Settings.AppSettings.Autostart.Apply(); // start with Windows (on by default), at Fetchly's current path
            ListenForShowRequests();
            _ = StartAsync(desktop, vm);
        }

        base.OnFrameworkInitializationCompleted();
    }

    /// <summary>Shows the main window in front (from the tray, or when Fetchly is started again).</summary>
    public static void ShowMainWindow()
    {
        if ((Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime)?.MainWindow is not { } w) return;
        if (w.WindowState == WindowState.Minimized) w.WindowState = WindowState.Normal;
        w.Show();
        w.Activate();
        // Windows does not let a background app take the focus; a moment on top makes it seen.
        w.Topmost = true;
        w.Topmost = false;
    }

    private void AddTrayIcon(IClassicDesktopStyleApplicationLifetime desktop)
    {
        var open = new NativeMenuItem("Open Fetchly");
        open.Click += (_, _) => ShowMainWindow();
        var quit = new NativeMenuItem("Quit");
        quit.Click += (_, _) => desktop.Shutdown(); // the main window still saves its place as it closes
        var menu = new NativeMenu();
        menu.Items.Add(open);
        menu.Items.Add(new NativeMenuItemSeparator());
        menu.Items.Add(quit);
        var tray = new TrayIcon
        {
            Icon = new WindowIcon(Avalonia.Platform.AssetLoader.Open(new Uri("avares://Fetchly/Assets/fetchly.ico"))),
            ToolTipText = "Fetchly",
            Menu = menu,
        };
        tray.Clicked += (_, _) => ShowMainWindow();
        TrayIcon.SetIcons(this, new TrayIcons { tray });
        desktop.Exit += (_, _) => tray.IsVisible = false; // no ghost icon left behind
    }

    /// <summary>Fetchly started again while this one runs: that start ends, and this one shows its window.</summary>
    private static void ListenForShowRequests()
    {
        if (Program.ShowRequest is not { } ev) return;
        var t = new System.Threading.Thread(() =>
        {
            while (ev.WaitOne())
                Avalonia.Threading.Dispatcher.UIThread.Post(ShowMainWindow);
        }) { IsBackground = true, Name = "Show requests" };
        t.Start();
    }
    private static async System.Threading.Tasks.Task StartAsync(IClassicDesktopStyleApplicationLifetime desktop, MainViewModel vm)
    {
        try
        {
            AppManager = await AppManager.CreateAsync(Services.GetRequiredService<NavigationService>());

            _ = AppManager.apiService.WarmUpAsync();                      // start the server in the background

            Downloads = new DownloadManager( AppManager.apiService.GetCoreAsync, a => Avalonia.Threading.Dispatcher.UIThread.Post(a));
            Downloads.Start();                                       // background listener; also starts the server
            desktop.Exit += (_, _) => { Downloads.Dispose(); AppManager.apiService.StopCore(); };

            vm.Attach(Downloads, AppManager.apiService);             // back on the UI thread here
        }
        catch (Exception ex)
        {
            // The window is already open: say what went wrong there (closing it exits as usual),
            // rather than vanishing without a word.
            System.Diagnostics.Debug.WriteLine(ex);
            vm.ShowStartupError(ex);
        }
    }
}