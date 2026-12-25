using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.ApplicationLifetimes;
using Avalonia.Input.Platform;
using Avalonia.Media;
using Avalonia.Media.Immutable;
using Avalonia.Styling;
using Avalonia.Threading;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Controls;
using Fetchly.Dialogs.DownloadFilesDialog;
using Fetchly.Dialogs.NewDownloadDialog;
using Fetchly.Settings;
using Fetchly.Models;
using Fetchly.Service;
using Fetchly.Services;
using Microsoft.Extensions.DependencyInjection;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.ViewModels;

/// <summary>
/// The main window: the download list with its filters, the selected download's details, the
/// link bar, the live speed and the engine status. Live data comes from <see cref="DownloadManager"/>
/// (the /v1/events stream); <see cref="Attach"/> connects it once the services are up.
/// </summary>
public partial class MainViewModel : ViewModelBase
{
    private const int HistoryLength = 40;
    private static readonly TimeSpan NoticeLifetime = TimeSpan.FromSeconds(6);

    private readonly Dictionary<string, JobRowViewModel> _byId = new();
    private readonly DispatcherTimer _tick;
    private DownloadManager? _downloads;
    private ApiService? _api;
    private long _order;
    private bool _healthLoaded;
    private DateTime _noticeAt;

    public MainViewModel()
    {
        static IBrush B(string hex) => new ImmutableSolidColorBrush(Color.Parse(hex));
        LoadAtOnce();
        LoadSpeedLimit();
        WhenDone = WhenDoneOptions[0];

        StatusFilters = new ObservableCollection<FilterItem>
        {
            new("all", "All", _ => true, B("#8b93a1")),
            new("running", "Downloading", r => r.IsRunning, B("#4f8cff")),
            new("queued", "Queued", r => r.IsWaiting, B("#8b93a1")),   // waiting to start, in start order (later ones too)
            new("paused", "Paused", r => r.IsPaused, B("#c9962f")),
            new("completed", "Done", r => r.IsCompleted, B("#22c55e")),
            new("failed", "Failed", r => r.IsFailed, B("#ef4444")),
            new("cancelled", "Cancelled", r => r.IsCancelled, B("#8b93a1")),
        };
        KindFilters = new ObservableCollection<FilterItem>
        {
            new("video", "Video", r => r.Kind == "video", icon: Icons.Video),
            new("audio", "Audio", r => r.Kind == "audio", icon: Icons.Audio),
            new("image", "Pictures", r => r.Kind == "image", icon: Icons.Image),
            new("other", "Other files", r => r.Kind is not ("video" or "audio" or "image"), icon: Icons.File),
        };
        SelectedStatus = StatusFilters[0];

        _tick = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        _tick.Tick += (_, _) => Tick();
        _tick.Start();
        Refresh();
    }

    // ---------- list and filters ----------

    /// <summary>The rows the current filters let through, newest first.</summary>
    public ObservableCollection<JobRowViewModel> Rows { get; } = new();
    public ObservableCollection<FilterItem> StatusFilters { get; }
    public ObservableCollection<FilterItem> KindFilters { get; }

    [ObservableProperty, NotifyPropertyChangedFor(nameof(ListTitle))]
    public partial FilterItem? SelectedStatus { get; set; }

    [ObservableProperty, NotifyPropertyChangedFor(nameof(ListTitle))]
    public partial FilterItem? SelectedKind { get; set; }

    [ObservableProperty, NotifyPropertyChangedFor(nameof(HasSelection), nameof(HasNoSelection))]
    public partial JobRowViewModel? SelectedRow { get; set; }

    public bool HasSelection => SelectedRow != null;
    public bool HasNoSelection => SelectedRow == null;

    public string ListTitle
    {
        get
        {
            var filters = SelectedKind != null && SelectedStatus is { Key: not "all" } ? $"{SelectedStatus.Label} · {SelectedKind.Label}"
                : SelectedKind != null ? SelectedKind.Label
                : SelectedStatus is { Key: not "all" } ? SelectedStatus.Label
                : "";
            if (SelectedQueue != null) return filters.Length > 0 ? $"{SelectedQueue.Name} · {filters}" : SelectedQueue.Name;
            return filters.Length > 0 ? filters : "All downloads";
        }
    }

    [ObservableProperty] public partial bool IsEmpty { get; set; } = true;
    [ObservableProperty] public partial string EmptyText { get; set; } = "";

    partial void OnSelectedStatusChanged(FilterItem? value)
    {
        if (value == null) SelectedStatus = StatusFilters[0];   // the status list always has a choice
        else Refresh();
    }

    partial void OnSelectedKindChanged(FilterItem? value) => Refresh();

    // ---------- header ----------

    [ObservableProperty] public partial string LinkText { get; set; } = "";
    [ObservableProperty] public partial string TotalSpeedText { get; set; } = "0 KB/s";
    [ObservableProperty] public partial string ActiveText { get; set; } = "Nothing downloading";
    public ObservableCollection<double> SpeedHistory { get; } = new(Enumerable.Repeat(0.0, HistoryLength));

    // ---------- downloads at once ----------

    /// <summary>One choice of the "at a time" picker.</summary>
    public sealed record AtOnceOption(int Value)
    {
        public override string ToString() => $"{Value} at a time";
    }

    public IReadOnlyList<AtOnceOption> AtOnceOptions { get; } =
        new[] { 1, 2, 3, 4, 5, 6, 8, 10 }.Select(n => new AtOnceOption(n)).ToArray();

    /// <summary>How many downloads run at once; the rest wait in the queue. Saved, and sent to the engine.</summary>
    [ObservableProperty] public partial AtOnceOption? AtOnce { get; set; }

    private void LoadAtOnce()
    {
        var n = Fetchly.Settings.AppSettings.LoadMaxActive();
        // A value saved outside the list (e.g. 7) still shows, as its own entry.
        AtOnce = AtOnceOptions.FirstOrDefault(o => o.Value == n) ?? new AtOnceOption(n);
    }

    partial void OnAtOnceChanged(AtOnceOption? oldValue, AtOnceOption? newValue)
    {
        if (newValue == null || oldValue == null || newValue.Value == oldValue.Value) return;   // first load
        Fetchly.Settings.AppSettings.SaveMaxActive(newValue.Value);
        _ = ApplyAtOnceAsync(newValue.Value);
    }

    private async Task ApplyAtOnceAsync(int n)
    {
        if (_api == null) return;
        try { await _api.SetMaxActiveAsync(n); }
        catch (Exception ex) { ShowNotice("Could not change how many run at once: " + ApiService.Describe(ex)); }
    }

    /// <summary>A speed limit the user can pick; 0 KB/s = no limit.</summary>
    public sealed record SpeedOption(int KB)
    {
        public override string ToString() => KB <= 0 ? "No limit"
            : KB % 1024 == 0 ? $"{KB / 1024} MB/s" : $"{KB} KB/s";
    }

    public IReadOnlyList<SpeedOption> SpeedOptions { get; } =
        new[] { 0, 50, 100, 200, 300, 500, 1024, 2048, 5120, 10240 }.Select(kb => new SpeedOption(kb)).ToArray();

    /// <summary>The most all downloads together may use. Saved, and sent to the engine: running
    /// downloads slow down or speed up at once.</summary>
    [ObservableProperty, NotifyPropertyChangedFor(nameof(SpeedLimitText))]
    public partial SpeedOption? SpeedLimit { get; set; }

    /// <summary>"Limited to 300 KB/s" next to the total speed; empty without a limit.</summary>
    public string SpeedLimitText => SpeedLimit is { KB: > 0 } s ? "Limited to " + s : "";

    private void LoadSpeedLimit()
    {
        var kb = AppSettings.LoadSpeedLimitKB();
        SpeedLimit = SpeedOptions.FirstOrDefault(o => o.KB == kb) ?? new SpeedOption(kb);
    }

    partial void OnSpeedLimitChanged(SpeedOption? oldValue, SpeedOption? newValue)
    {
        if (newValue == null || oldValue == null || newValue.KB == oldValue.KB) return;   // first load
        AppSettings.SaveSpeedLimitKB(newValue.KB);
        _ = ApplySpeedLimitAsync(newValue.KB);
    }

    /// <summary>Hands the proxy to the engine; the problem in words, or null when it took it.</summary>
    public async Task<string?> ApplyProxyAsync(string engineProxy)
    {
        if (_api == null) return null;   // the engine reads it from the settings when it starts
        try
        {
            using (ApiService.Because("Settings: proxy"))
                await _api.SetProxyAsync(engineProxy);
            return null;
        }
        catch (Exception ex) { return ApiService.Describe(ex); }
    }

    /// <summary>Hands the browser pairing code to the engine ("" = unpaired); the problem in words, or null.</summary>
    public async Task<string?> ApplyPairingAsync(string code)
    {
        if (_api == null) return null;   // the engine reads it from the settings when it starts
        try
        {
            using (ApiService.Because("Settings: browser pairing"))
                await _api.SetPairingAsync(code);
            return null;
        }
        catch (Exception ex) { return ApiService.Describe(ex); }
    }

    /// <summary>"off", "waiting" or "connected" (see ApiService.GetBridgeStatusAsync); "off" without an engine.</summary>
    public async Task<string> BridgeStatusAsync()
    {
        if (_api == null) return "off";
        try { return await _api.GetBridgeStatusAsync(); }
        catch (Exception) { return "off"; }
    }

    private async Task ApplySpeedLimitAsync(int kb)
    {
        if (_api == null) return;
        try { await _api.SetSpeedLimitAsync(kb * 1024L); }
        catch (Exception ex) { ShowNotice("Could not change the speed limit: " + ApiService.Describe(ex)); }
    }

    [ObservableProperty, NotifyPropertyChangedFor(nameof(ThemeIcon), nameof(ThemeToolTip))]
    public partial bool IsDarkTheme { get; set; } = true;

    public Geometry ThemeIcon => IsDarkTheme ? Icons.Sun : Icons.Moon;
    public string ThemeToolTip => IsDarkTheme ? "Switch to light theme" : "Switch to dark theme";

    // ---------- engine status ----------

    [ObservableProperty] public partial bool EngineOk { get; set; }
    [ObservableProperty] public partial string EngineText { get; set; } = "Starting the engine…";
    [ObservableProperty] public partial bool ToolsOk { get; set; }
    [ObservableProperty] public partial string ToolsText { get; set; } = "Checking ffmpeg and yt-dlp…";

    // ---------- problem banner ----------
    // One banner under the header for problems that stop Fetchly from working: the engine not
    // running (an error; it clears itself once the engine is reached) or a missing tool (a
    // warning the user can dismiss). The engine problem wins when both apply.

    /// <summary>How long the engine may be unreachable before the banner says so (it normally starts in a second).</summary>
    private static readonly TimeSpan EngineGrace = TimeSpan.FromSeconds(8);

    [ObservableProperty, NotifyPropertyChangedFor(nameof(HasBanner))]
    public partial string BannerTitle { get; set; } = "";
    [ObservableProperty] public partial string BannerText { get; set; } = "";
    [ObservableProperty] public partial bool BannerIsError { get; set; }
    [ObservableProperty] public partial bool BannerCanDismiss { get; set; }
    public bool HasBanner => BannerTitle.Length > 0;

    private string _bannerDetails = "";
    private string? _toolWarningTitle, _toolWarningText;
    private bool _toolWarningDismissed;
    private Exception? _startupError;

    /// <summary>Called when the app could not finish starting: the window stays open and says why.</summary>
    public void ShowStartupError(Exception ex)
    {
        _startupError = ex;
        UpdateBanner();
    }

    private void UpdateBanner()
    {
        var failingFor = _downloads?.FailingSince is { } since ? DateTime.UtcNow - since : TimeSpan.Zero;
        if (_startupError != null)
        {
            SetBanner(true, false, "Fetchly could not start", Explain(_startupError), _startupError.ToString());
        }
        else if (_downloads is { IsConnected: false, LastError: { } err } && failingFor > EngineGrace)
        {
            SetBanner(true, false, "Fetchly's download engine isn't running",
                Explain(err) + " Fetchly keeps trying in the background.",
                err + Environment.NewLine + Environment.NewLine + "Engine output:" + Environment.NewLine + (_api?.CoreDiagnostics ?? ""));
        }
        else if (_toolWarningTitle != null && !_toolWarningDismissed)
        {
            SetBanner(false, true, _toolWarningTitle, _toolWarningText ?? "", _toolWarningText ?? "");
        }
        else
        {
            SetBanner(false, false, "", "", "");
        }
    }

    private void SetBanner(bool error, bool canDismiss, string title, string text, string details)
    {
        BannerIsError = error;
        BannerCanDismiss = canDismiss;
        BannerTitle = title;
        BannerText = text;
        _bannerDetails = details;
    }

    /// <summary>Turns why the engine could not be reached into words a user can act on.</summary>
    private static string Explain(Exception ex) => ex switch
    {
        FileNotFoundException => "Part of Fetchly is missing (core\\mediadetectd.exe). Reinstall Fetchly to fix this.",
        TimeoutException => "It did not start in time. An antivirus program may be blocking it (core\\mediadetectd.exe); allowing it there usually fixes this.",
        System.ComponentModel.Win32Exception w => $"Windows would not start it ({w.Message}). An antivirus program may be blocking core\\mediadetectd.exe.",
        System.Net.Http.HttpRequestException => "It started, but Fetchly can't connect to it. A firewall or security program may be blocking connections on this computer (127.0.0.1).",
        InvalidOperationException io when io.Message.StartsWith("The download service stopped while starting", StringComparison.Ordinal)
            => "It stopped as soon as it started. " + LastLineOf(io.Message),
        _ => ex.Message,
    };

    private static string LastLineOf(string s)
    {
        var lines = s.Split('\n', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries);
        var last = lines.Length > 0 ? lines[^1] : s;
        return last.Length > 300 ? last[..300] + "…" : last;
    }

    [RelayCommand]
    private async Task CopyBannerDetails()
    {
        var owner = (Application.Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime)?.MainWindow;
        if (owner?.Clipboard is { } clipboard && _bannerDetails.Length > 0)
        {
            await clipboard.SetTextAsync(_bannerDetails);
            ShowNotice("Details copied.");
        }
    }

    [RelayCommand]
    private void DismissBanner()
    {
        if (!BannerCanDismiss) return;
        _toolWarningDismissed = true;
        UpdateBanner();
    }

    /// <summary>A short message after an action failed; clears itself after a few seconds.</summary>
    [ObservableProperty, NotifyPropertyChangedFor(nameof(HasNotice))]
    public partial string Notice { get; set; } = "";
    public bool HasNotice => Notice.Length > 0;

    // ---------- wiring ----------

    /// <summary>Connects the live data. Call once, on the UI thread, after the services started.</summary>
    public void Attach(DownloadManager downloads, ApiService api)
    {
        _downloads = downloads;
        _api = api;
        downloads.JobChanged += OnJobChanged;     // raised on the UI thread
        downloads.JobRemoved += OnJobRemoved;
        downloads.BrowserRequest += OnBrowserRequest;
        foreach (var job in downloads.Jobs.OrderBy(j => j.LastTry))
            Upsert(job);
        AttachQueues(downloads);
        Refresh();

        _clipboard = new ClipboardWatcher(() => MainWindow()?.Clipboard) { Enabled = AppSettings.LoadWatchClipboard() };
        _clipboard.LinkCopied += OnLinkCopied;
        _clipboard.Start();

        _scheduleTimer = new DispatcherTimer(TimeSpan.FromSeconds(20), DispatcherPriority.Background, (_, _) => _ = ScheduleTick());
        _scheduleTimer.Start();
        _ = ScheduleTick();

        if (Application.Current is { } app)
        {
            IsDarkTheme = app.ActualThemeVariant == ThemeVariant.Dark;
            app.ActualThemeVariantChanged += (_, _) => IsDarkTheme = app.ActualThemeVariant == ThemeVariant.Dark;
        }
    }

    private void OnJobChanged(DownloadJobInfo job)
    {
        bool moved = Upsert(job);
        if (moved) Refresh();
        if (moved && _byId.TryGetValue(job.Id, out var row))
        {
            if (row.IsCompleted) _ = CheckForVirusesAsync(row);   // first, so "Download complete" shows it
            OnRowStateChanged(row);
            if (row.IsCompleted) _doneSinceArmed = true;
        }
        if (moved) CheckWhenDone();
    }

    // ---------- virus check of finished downloads ----------

    private static readonly SemaphoreSlim VirusChecks = new(2);   // a batch finishing does not start a dozen scans

    /// <summary>Checks a download that just finished, as Settings says (Windows' antivirus by default).</summary>
    private async Task CheckForVirusesAsync(JobRowViewModel row)
    {
        var mode = AppSettings.LoadVirusCheck();
        if (mode == VirusCheckMode.Off || row.Output is not { Length: > 0 } path) return;
        row.IsVirusChecking = true;
        row.VirusText = "Checking for viruses…";
        VirusResult r;
        await VirusChecks.WaitAsync();
        try { r = await VirusCheck.CheckAsync(mode, path, row.Page, AppSettings.LoadVirusProgram(), AppSettings.LoadVirusArgs(), CancellationToken.None); }
        catch (Exception ex) { r = new VirusResult(VirusVerdict.Failed, "The virus check could not run: " + ex.Message); }
        finally { VirusChecks.Release(); }
        row.IsVirusChecking = false;
        row.VirusText = r.Text;
        row.IsThreat = r.Verdict is VirusVerdict.Threat or VirusVerdict.Removed;
        if (row.IsThreat) ShowNotice($"{row.Name}: {r.Text}");
    }

    // ---------- progress and "download complete" windows ----------

    private readonly Dictionary<string, Window> _progress = new();
    // Downloads started in this session (or whose window was opened): their end is announced.
    private readonly HashSet<string> _watched = new();

    /// <summary>A download was started from a dialog: watch it, and open its window if the setting says so.</summary>
    private void Started(DownloadJobInfo job, bool later, bool showWindow)
    {
        if (string.IsNullOrEmpty(job.Id)) return;
        _watched.Add(job.Id);
        // Opened by RunNewDownload once the dialog has closed, so it gets the focus.
        if (!later && showWindow && AppSettings.LoadShowProgress()) _progressToShow = job.Id;
    }

    private string? _progressToShow;

    /// <summary>Opens (or brings forward) a download's progress window. Double-clicking a row does this.</summary>
    [RelayCommand]
    private void OpenProgress(JobRowViewModel? row)
    {
        row ??= SelectedRow;
        if (row == null) return;
        if (row.IsCompleted) { OpenRowFile(row); return; }   // a finished one: open the file, as in XDM
        OpenProgressFor(row.Id);
    }

    private void OpenProgressFor(string id, bool focus = true)
    {
        if (!_byId.TryGetValue(id, out var row)) return;
        if (_progress.TryGetValue(id, out var open))
        {
            if (open.WindowState == WindowState.Minimized) open.WindowState = WindowState.Normal;
            open.Activate();
            return;
        }
        _watched.Add(id);
        var vm = new Dialogs.ProgressDialog.ProgressViewModel(row, new Dialogs.ProgressDialog.ProgressActions(
            Pause: r => _api?.PauseDownloadAsync(r.Id) ?? Task.CompletedTask,
            Resume: r => _api?.ResumeDownloadAsync(r.Id) ?? Task.CompletedTask,
            Cancel: r => _api?.CancelDownloadAsync(r.Id) ?? Task.CompletedTask,
            ShowInFolder: ShowRowInFolder));
        var w = new Dialogs.ProgressDialog.ProgressView(vm);
        _progress[id] = w;
        w.Closed += (_, _) => _progress.Remove(id);
        w.Show();
        if (focus)
        {
            // Windows keeps the focus where it is for a new window of a busy app: bring it forward,
            // and once more after the dialog that started it has finished closing.
            w.Activate();
            Dispatcher.UIThread.Post(() => { w.Topmost = true; w.Topmost = false; w.Activate(); }, DispatcherPriority.Background);
        }
    }

    /// <summary>A watched download ended: its progress window closes, and a finished one is announced.</summary>
    private void OnRowStateChanged(JobRowViewModel row)
    {
        if (!_watched.Contains(row.Id)) return;
        if (row.IsCompleted || row.IsCancelled)
        {
            _watched.Remove(row.Id);
            if (_progress.TryGetValue(row.Id, out var w)) w.Close();
            if (row.IsCompleted && AppSettings.LoadShowComplete())
            {
                var done = new Dialogs.CompleteDialog.CompleteView(
                    new Dialogs.CompleteDialog.CompleteViewModel(row, OpenRowFile, ShowRowInFolder));
                done.Show();
                done.Activate();
            }
        }
        // A failed one keeps its window open, showing why; resuming it carries on in the same window.
    }

    private void OnJobRemoved(string id)
    {
        _watched.Remove(id);
        if (_progress.TryGetValue(id, out var w)) w.Close();
        if (!_byId.Remove(id, out var row)) return;
        if (SelectedRow == row) SelectedRow = null;
        Refresh();
        CheckWhenDone();
    }

    /// <summary>Adds or updates a row. True when the list must be re-filtered (new row, new state or new place in the queue).</summary>
    private bool Upsert(DownloadJobInfo job)
    {
        if (string.IsNullOrEmpty(job.Id)) return false;
        if (_byId.TryGetValue(job.Id, out var row))
            return row.Update(job);
        _byId[job.Id] = new JobRowViewModel(job, ++_order);
        return true;
    }

    /// <summary>Re-applies the filters and counts. Changes <see cref="Rows"/> in place (moves, inserts,
    /// removes), so the selection and scroll position survive.</summary>
    private void Refresh()
    {
        // Places in each queue: its waiting downloads in the order they will start.
        RefreshQueuePlaces();

        foreach (var f in StatusFilters) f.Count = _byId.Values.Count(f.Match);
        foreach (var f in KindFilters) f.Count = _byId.Values.Count(f.Match);

        var status = SelectedStatus ?? StatusFilters[0];
        var queue = SelectedQueue;
        var queueIndex = Queues.Select((q, i) => (q.Id, i)).ToDictionary(x => x.Id, x => x.i);
        var wanted = _byId.Values
            .Where(r => status.Match(r) && (SelectedKind == null || SelectedKind.Match(r)) && (queue == null || r.QueueId == queue.Id))
            // A queue shows as its line: running first, then the waiting ones in start order, then the rest.
            .OrderBy(r => queue == null ? 0 : r.IsRunning ? 0 : r.IsWaiting ? 1 : 2)
            .ThenBy(r => status.Key == "queued" && queue == null ? queueIndex.GetValueOrDefault(r.QueueId) : 0)
            .ThenBy(r => status.Key == "queued" || queue != null ? r.QueuePos : 0)   // the queue: next to start first
            .ThenByDescending(r => r.LastTry)
            .ThenByDescending(r => r.Order)
            .ToList();

        var selected = SelectedRow;   // a moved row can lose the ListBox selection: put it back
        var keep = wanted.ToHashSet();
        for (int i = Rows.Count - 1; i >= 0; i--)
            if (!keep.Contains(Rows[i])) Rows.RemoveAt(i);
        for (int i = 0; i < wanted.Count; i++)
        {
            if (i < Rows.Count && Rows[i] == wanted[i]) continue;
            int at = Rows.IndexOf(wanted[i]);
            if (at >= 0) Rows.Move(at, i);
            else Rows.Insert(i, wanted[i]);
        }
        if (selected != null && keep.Contains(selected) && SelectedRow != selected) SelectedRow = selected;

        IsEmpty = Rows.Count == 0;
        EmptyText = _byId.Count == 0
            ? "No downloads yet. Paste a link above and press Detect."
            : "Nothing here with these filters.";
    }

    private void Tick()
    {
        double total = 0;
        int active = 0, waiting = 0;
        foreach (var r in _byId.Values)
        {
            if (r.IsQueued) waiting++;
            if (!r.IsRunning) continue;
            active++;
            total += r.SpeedBytes;
        }
        double mbps = total / 1048576.0;
        TotalSpeedText = DownloadJobInfo.FormatSpeed(total);
        ActiveText = active == 0 && waiting == 0 ? "Nothing downloading"
            : waiting == 0 ? $"{active} downloading"
            : $"{active} downloading · {waiting} waiting";
        SpeedHistory.RemoveAt(0);
        SpeedHistory.Add(mbps);

        bool connected = _downloads?.IsConnected == true;
        bool failing = _downloads?.FailingSince is { } since && DateTime.UtcNow - since > EngineGrace;
        EngineOk = connected;
        EngineText = connected ? "Engine running"
            : _startupError != null || failing ? "Engine not running"
            : _downloads == null ? "Starting the engine…" : "Connecting to the engine…";
        if (connected && !_healthLoaded) _ = LoadHealthAsync();
        UpdateBanner();

        if (HasNotice && DateTime.UtcNow - _noticeAt > NoticeLifetime) Notice = "";
    }

    private async Task LoadHealthAsync()
    {
        if (_api == null) return;
        _healthLoaded = true;
        try
        {
            var h = await _api.GetHealthAsync();
            ToolsOk = h.Ffmpeg && h.YtDlp && h.Deno;
            ToolsText = (h.Ffmpeg, h.YtDlp) switch
            {
                (true, true) => h.Deno ? "ffmpeg · yt-dlp found" : "deno not found: YouTube may fail",
                (true, false) => "yt-dlp not found",
                (false, true) => "ffmpeg not found",
                _ => "ffmpeg and yt-dlp not found",
            };
            (_toolWarningTitle, _toolWarningText) = (h.Ffmpeg, h.YtDlp) switch
            {
                (true, true) when h.Deno => ((string?)null, (string?)null),
                (true, true) => ("deno is missing",
                    "yt-dlp needs it for YouTube: without it some YouTube downloads fail with \"403 Forbidden\". Reinstall Fetchly to get it back."),
                (false, true) => ("ffmpeg is missing",
                    "Videos whose picture and sound come separately (most sites) can't be saved, and streams may fail. Reinstall Fetchly to get it back."),
                (true, false) => ("yt-dlp is missing",
                    "YouTube and many other sites won't be found; direct links still work. Reinstall Fetchly to get it back."),
                _ => ("ffmpeg and yt-dlp are missing",
                    "Most video sites won't work; direct links to files still do. Reinstall Fetchly to get them back."),
            };
            UpdateBanner();
            if (h.YtDlp && !_ytDlpChecked)
            {
                _ytDlpChecked = true;
                _ = AutoUpdateYtDlpAsync();
            }
            if (!_appUpdateChecked)
            {
                _appUpdateChecked = true;
                _ = AutoUpdateAppAsync();
            }
        }
        catch (Exception)
        {
            _healthLoaded = false;   // try again on a later tick
        }
    }

    private bool _ytDlpChecked;

    /// <summary>Once a session, if a day has passed since the last check: update yt-dlp in the background.</summary>
    private async Task AutoUpdateYtDlpAsync()
    {
        if (!YtDlpTool.AutoCheckDue()) return;
        try
        {
            // The update can be a 20 MB download: never let it take the line from the user's downloads.
            while (_byId.Values.Any(r => r.IsRunning || r.IsQueued))
                await Task.Delay(TimeSpan.FromSeconds(30));
            var r = await Task.Run(() => YtDlpTool.UpdateAsync());
            if (r.Updated) ShowNotice(r.Message);   // only news is worth a notice
        }
        catch (Exception) { /* tried again next start */ }
    }

    // ---------- Fetchly's own updates (Services/AppUpdater.cs) ----------

    private bool _appUpdateChecked;
    private AppUpdate? _update;
    private string? _updatePath;

    /// <summary>The bar under the header when an update is ready: "Fetchly 1.0.30 is ready to install."</summary>
    [ObservableProperty, NotifyPropertyChangedFor(nameof(HasUpdateBar))]
    public partial string UpdateBarText { get; set; } = "";
    [ObservableProperty] public partial string UpdateBarNotes { get; set; } = "";
    public bool HasUpdateBar => UpdateBarText.Length > 0;

    /// <summary>The update downloaded and checked, waiting for "Restart to update"; null when there is none.</summary>
    public AppUpdate? ReadyUpdate => _updatePath != null ? _update : null;

    /// <summary>Once a session, if a day has passed since the last check: look for a newer Fetchly and
    /// download it quietly; the bar then offers to restart.</summary>
    private async Task AutoUpdateAppAsync()
    {
        if (!AppSettings.LoadAppAutoUpdate() || !AppUpdater.Configured) return;
        if (AppSettings.LoadAppUpdateLastCheck() is { } last && DateTime.UtcNow - last < TimeSpan.FromDays(1)) return;
        try { await CheckAppUpdateAsync(); }
        catch (Exception) { /* tried again next start */ }
    }

    /// <summary>Looks for a newer Fetchly and downloads it. Returns what happened, in words (for Settings).
    /// Throws when the check or the download fails.</summary>
    public async Task<string> CheckAppUpdateAsync(IProgress<double>? progress = null)
    {
        var u = await AppUpdater.CheckAsync();
        AppSettings.SaveAppUpdateLastCheck(DateTime.UtcNow);
        if (u == null) return $"Fetchly {AppUpdater.Current.ToString(3)} is the newest version.";
        if (AppUpdater.Current < u.MinFrom)
        {
            _update = u;
            UpdateBarText = $"Fetchly {u.VersionText} is out. This copy is too old to update itself: install it with the full installer.";
            return UpdateBarText;
        }
        var path = await AppUpdater.DownloadAsync(u, progress);
        _update = u;
        _updatePath = path;
        UpdateBarText = $"Fetchly {u.VersionText} is ready to install.";
        UpdateBarNotes = u.Notes.Length > 0 ? u.Notes : "Fetchly closes, updates and opens again in a few seconds.";
        OnPropertyChanged(nameof(ReadyUpdate));
        RestartToUpdateCommand.NotifyCanExecuteChanged();
        return UpdateBarText;
    }

    private bool CanRestartToUpdate() => _updatePath != null;

    /// <summary>Runs the update and closes Fetchly; the update opens it again. Downloads in progress
    /// are paused by the engine as it stops, and continue when Fetchly is back.</summary>
    [RelayCommand(CanExecute = nameof(CanRestartToUpdate))]
    private async Task RestartToUpdate()
    {
        if (_updatePath == null || _update == null) return;
        try { await AppUpdater.StartInstallAsync(_updatePath, _update); }
        catch (Exception ex)
        {
            ShowNotice("Could not start the update: " + ex.Message);
            return;
        }
        if (Avalonia.Application.Current?.ApplicationLifetime is Avalonia.Controls.ApplicationLifetimes.IClassicDesktopStyleApplicationLifetime desktop)
            desktop.Shutdown();
    }

    /// <summary>Hides the bar for now; it comes back next time Fetchly starts.</summary>
    [RelayCommand]
    private void UpdateLater() => UpdateBarText = "";

    private void ShowNotice(string text)
    {
        Notice = text;
        _noticeAt = DateTime.UtcNow;
    }

    // ---------- commands ----------

    /// <summary>Opens the add-download dialog; with a link in the bar it starts scanning it at once.</summary>
    [RelayCommand]
    private async Task Detect()
    {
        if (_api == null || _downloads == null)
        {
            ShowNotice("The engine is still starting. Try again in a moment.");
            return;
        }
        var link = LinkText.Trim();
        LinkText = "";
        if (BatchLinks.HasSeveral(link))
        {
            using (ApiService.Because("Link bar: several links"))
                await ShowBatch(link);   // several links pasted at once: a batch
            return;
        }
        using (ApiService.Because("Link bar: Detect"))
            await OpenDownloadDialog(link.Length > 0 ? link : null, null);
    }

    /// <summary>Batch download: a numbered address or a list of links, each added with its best quality.</summary>
    [RelayCommand]
    private Task Batch() => ShowBatch(null);

    private async Task ShowBatch(string? pasted)
    {
        if (_api == null || _downloads == null)
        {
            ShowNotice("The engine is still starting. Try again in a moment.");
            return;
        }
        if (MainWindow() is not { } owner) return;
        var api = _api;
        var downloads = _downloads;
        var categories = Settings.Categories.Load();
        var target = TargetQueue();   // the queue picked in the sidebar when the batch opened
        var vm = new Dialogs.BatchDialog.BatchViewModel(async (url, later, ct) =>
        {
            var scan = await api.ScanLinkAsync(url, ct);
            var item = scan.Items?.FirstOrDefault(i => i.Kind == "video") ?? scan.Items?.FirstOrDefault(i => i.Kind == "audio") ?? scan.Items?.FirstOrDefault();
            if (item == null) throw new InvalidOperationException("Nothing to download was found there.");
            var folder = Settings.Categories.ForFile(categories, item.Kind, item.Variants?.FirstOrDefault()?.Format).FolderPath;
            var job = await api.StartDownloadAsync(scan.ScanId, "best", null, folder, AppSettings.LoadConnections(), later, ct, ManyOnExists(), queue: target);
            downloads.Track(job);
            Started(job, later, showWindow: false);   // a window per file would bury the screen
        }, pasted);
        _addDialogs++;
        try { await Dialogs.BatchDialog.BatchView.ShowAsync(owner, vm); }
        finally { _addDialogs--; }
    }

    /// <summary>Opens the add-download dialog. With a link it scans it at once; with a handoff from
    /// the browser extension the first scan is of what the browser sent (the page as the browser
    /// saw it, with its cookies), and a link typed in afterwards is scanned as usual.</summary>
    /// <param name="alone">From outside Fetchly (the browser, a copied link): the dialog opens on its own,
    /// without bringing the main window up, unless the user is in that window right now.</param>
    private async Task OpenDownloadDialog(string? link, BrowserHandoff? fromBrowser, bool alone = false)
    {
        _addDialogs++;
        try { await AddDownload(link, fromBrowser, alone); }
        finally { _addDialogs--; }
    }

    private async Task AddDownload(string? link, BrowserHandoff? fromBrowser, bool alone)
    {
        if (_api == null || _downloads == null) return;
        var main = MainWindow();
        var inMain = main is { IsVisible: true, IsActive: true } && main.WindowState != WindowState.Minimized;
        Window? owner = alone && !inMain ? null : main;
        if (owner == null && !alone) return;

        var api = _api;
        var downloads = _downloads;
        var handoff = fromBrowser;
        var vm = new DownloadFilesViewModel(
            scan: (url, ct) =>
            {
                if (handoff != null && url == handoff.Url)
                {
                    var id = handoff.Id;
                    handoff = null; // each handoff is scanned once
                    return api.ScanBrowserAsync(id, ct);
                }
                return api.ScanLinkAsync(url, ct);
            },
            start: async (scanId, select, folder, later) =>
            {
                var job = await api.StartDownloadAsync(scanId, select, null, folder, AppSettings.LoadConnections(), later, default, ManyOnExists(), queue: TargetQueue());
                downloads.Track(job);   // shows in the list at once
                Started(job, later, showWindow: false);   // "Download all": no window per file
                return job;
            });
        // A row's button opens New download over the list.
        vm.OpenNewDownload = args => ShowNewDownload(TopWindow() ?? owner, args);

        var url = fromBrowser?.Url ?? link;
        if (string.IsNullOrWhiteSpace(url))
        {
            // No link yet: the list dialog, to paste one into.
            await DownloadFilesView.ShowAsync(owner, vm);
            if (vm.SingleFile is { } one) await ShowNewDownload(owner, one);
            return;
        }

        // A link: New download opens at once and shows the scan going on. One file fills it in;
        // several hand over to the list, already filled; nothing found is said in the dialog.
        var title = !string.IsNullOrWhiteSpace(fromBrowser?.Title) ? fromBrowser!.Title! : NameInLink(url);
        var nd = NewDownloadViewModel.Scanning(title, url, PlanFn(), StartFn());
        var shown = RunNewDownload(owner, nd);
        var listNeeded = false;
        var scan = vm.OpenWithAsync(url);
        _ = FollowScan();
        async Task FollowScan()
        {
            try { await scan; } catch (Exception) { /* the list model reports it in Error */ }
            if (vm.SingleFile is { } single) nd.Fill(single);
            else if (vm.HasFiles) { listNeeded = true; nd.GiveWayToList(); }
            else nd.ScanFailed(vm.Error ?? "Nothing to download was found on that page.");
        }

        var started = await shown;
        if (listNeeded) await DownloadFilesView.ShowAsync(owner, vm);
        else if (!started) vm.CancelScan();   // closed while scanning: stop the scan
    }

    /// <summary>The name shown while a link is scanned: the file name in it, decoded ("My%20Song.mp3" is
    /// "My Song.mp3"), or the link itself when it has none.</summary>
    private static string NameInLink(string url)
    {
        if (!Uri.TryCreate(url, UriKind.Absolute, out var u)) return url;
        var last = u.Segments.LastOrDefault()?.Trim('/') ?? "";
        if (last.Length == 0) return url;
        try { return Uri.UnescapeDataString(last); } catch (Exception) { return last; }
    }

    private Func<string, string, System.Threading.CancellationToken, Task<PlanResponse>> PlanFn()
    {
        var api = _api!;
        return (scanId, select, ct) => api.PlanAsync(scanId, select, ct);
    }

    private Func<NewDownloadStart, Task> StartFn()
    {
        var api = _api!;
        var downloads = _downloads!;
        return async s =>
        {
            var mode = AppSettings.LoadOnExists();
            DownloadJobInfo job;
            try { job = await api.StartDownloadAsync(s.ScanId, s.Select, s.Name, s.Folder, s.Conns, s.Later, default, mode, s.Subs, s.Queue); }
            catch (Exception ex) when (mode == "ask" && ApiService.IsFileExists(ex))
            {
                var (file, folder) = TakenName(ex, s.Name, s.Folder);
                var owner = TopWindow() ?? MainWindow();
                var choice = owner == null ? "rename" : await Dialogs.FileExistsDialog.FileExistsView.AskAsync(owner, file, folder);
                if (choice == null) throw new OperationCanceledException();
                using var asked = ApiService.Because("'File already there' answered: " + choice);
                job = await api.StartDownloadAsync(s.ScanId, s.Select, s.Name, s.Folder, s.Conns, s.Later, default, choice, s.Subs, s.Queue);
            }
            downloads.Track(job);
            Started(job, s.Later, showWindow: true);
        };
    }

    /// <summary>The duplicate-name rule for many files at once (batch, "Download all"): no question per
    /// file, so "ask" adds a number.</summary>
    private static string ManyOnExists() => AppSettings.LoadOnExists() is "overwrite" ? "overwrite" : "rename";

    /// <summary>The file name and folder from the engine's "file_exists" refusal.</summary>
    private static (string File, string Folder) TakenName(Exception ex, string? name, string folder)
    {
        try
        {
            var body = (ex as Exceptions.ApiException)?.Body ?? "";
            var msg = System.Text.Json.JsonDocument.Parse(body).RootElement.GetProperty("error").GetProperty("message").GetString() ?? "";
            var m = System.Text.RegularExpressions.Regex.Match(msg, "^A file named \"(.+)\" is already in (.+)\\.$");
            if (m.Success) return (m.Groups[1].Value, m.Groups[2].Value);
        }
        catch (Exception) { }
        return (string.IsNullOrWhiteSpace(name) ? "This file" : name!, folder);
    }

    /// <summary>The New download dialog for one file of a scan; true when it was started or added.</summary>
    private Task<bool> ShowNewDownload(Window? owner, NewDownloadArgs args)
    {
        if (_api == null || _downloads == null) return Task.FromResult(false);
        return RunNewDownload(owner, new NewDownloadViewModel(args, PlanFn(), StartFn()));
    }

    /// <summary>Shows New download; when it started a download, its progress window opens and takes
    /// the focus once the dialog has closed (opened earlier, the closing dialog's owner took it back).</summary>
    private async Task<bool> RunNewDownload(Window? owner, NewDownloadViewModel vm)
    {
        _progressToShow = null;
        var started = await NewDownloadView.ShowAsync(owner, vm);
        if (_progressToShow is { } id)
        {
            _progressToShow = null;
            OpenProgressFor(id, focus: true);
        }
        return started;
    }

    /// <summary>The window on top (a dialog when one is open), to own the next dialog.</summary>
    private static Window? TopWindow()
    {
        var desktop = Application.Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime;
        return desktop?.Windows.LastOrDefault(w => w.IsVisible && w.IsActive)
            ?? desktop?.Windows.LastOrDefault(w => w.IsVisible);
    }

    /// <summary>The browser extension sent something: its dialog opens on its own (the main window stays
    /// as it is: hidden, minimized or behind).</summary>
    private void OnBrowserRequest(BrowserHandoff h)
    {
        using (ApiService.Because("Browser hand-off " + h.Id))
            _ = OpenDownloadDialog(null, h, alone: true);
    }

    private static Window? MainWindow()
        => (Application.Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime)?.MainWindow;

    // ---------- schedule and "when done" ----------

    /// <summary>A "when done" choice, shown as "When done: Shut down".</summary>
    public sealed record WhenDoneOption(WhenDoneAction Action)
    {
        public override string ToString() => "When done: " + ScheduleClock.Label(Action);
        public string Label => ScheduleClock.Label(Action);
    }

    public IReadOnlyList<WhenDoneOption> WhenDoneOptions { get; } = ScheduleClock.All.Select(a => new WhenDoneOption(a)).ToArray();

    /// <summary>What to do once every download has finished. One time only: it goes back to
    /// "Do nothing" after it acted or was cancelled, and is not kept when Fetchly closes, so a
    /// forgotten "Shut down" cannot switch the computer off another day.</summary>
    [ObservableProperty] public partial WhenDoneOption? WhenDone { get; set; }

    partial void OnWhenDoneChanged(WhenDoneOption? value) => _doneSinceArmed = false;

    private bool _doneSinceArmed;   // a download completed since "when done" was chosen
    private bool _countingDown;
    private DispatcherTimer? _scheduleTimer;
    private readonly ScheduleClock _scheduleClock = new();

    /// <summary>"Schedule starts today at 02:00" in the sidebar; empty when the schedule is off.</summary>
    [ObservableProperty, NotifyPropertyChangedFor(nameof(HasSchedule))]
    public partial string ScheduleText { get; set; } = "";
    public bool HasSchedule => ScheduleText.Length > 0;

    /// <summary>Every download has finished (none running or queued) and at least one completed since
    /// "when done" was chosen: count down, then act unless cancelled.</summary>
    private void CheckWhenDone()
    {
        if (WhenDone is not { Action: not WhenDoneAction.Nothing } choice || _countingDown || !_doneSinceArmed) return;
        if (_byId.Values.Any(r => r.IsRunning || r.IsQueued)) return;
        _countingDown = true;
        var vm = new Dialogs.WhenDoneDialog.WhenDoneViewModel(choice.Action);
        vm.Finished += go =>
        {
            _countingDown = false;
            WhenDone = WhenDoneOptions[0];
            if (go) DoWhenDone(choice.Action);
        };
        var w = new Dialogs.WhenDoneDialog.WhenDoneView(vm);
        w.Show();
        w.Activate();
    }

    [System.Runtime.InteropServices.DllImport("powrprof.dll", SetLastError = true)]
    private static extern bool SetSuspendState(bool hibernate, bool forceCritical, bool disableWakeEvent);

    private void DoWhenDone(WhenDoneAction a)
    {
        try
        {
            switch (a)
            {
                case WhenDoneAction.Sleep:
                    if (!SetSuspendState(false, false, false)) ShowNotice("Windows did not let Fetchly put the computer to sleep.");
                    break;
                case WhenDoneAction.ShutDown:
                    Process.Start(new ProcessStartInfo("shutdown.exe", "/s /t 0") { UseShellExecute = false, CreateNoWindow = true })?.Dispose();
                    break;
                case WhenDoneAction.CloseFetchly:
                    // Quits for real: closing the window would only hide it in the tray.
                    (Application.Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime)?.Shutdown();
                    break;
            }
        }
        catch (Exception ex) { ShowNotice("Could not do it: " + ex.Message); }
    }

    /// <summary>Settings changed the schedule: show it, and start or stop at once if that is due.</summary>
    public void ScheduleChanged() => _ = ScheduleTick();

    private async Task ScheduleTick()
    {
        var s = AppSettings.LoadSchedule();
        var now = DateTime.Now;
        ScheduleText = ScheduleClock.Describe(s, now);
        if (_api == null) return;
        using var because = ApiService.Because("Schedule");
        try
        {
            switch (_scheduleClock.Tick(s, now))
            {
                case ScheduleClock.Step.Start:
                    var started = await _api.StartQueueAsync();
                    if (started > 0 && s.AfterRun != WhenDoneAction.Nothing)
                        WhenDone = WhenDoneOptions.First(o => o.Action == s.AfterRun);
                    break;
                case ScheduleClock.Step.Stop:
                    var stopped = await _api.StopQueueAsync();
                    if (stopped > 0) ShowNotice($"The schedule paused {stopped} download(s) until its next start.");
                    break;
            }
        }
        catch (Exception ex) { ShowNotice("The schedule could not change the queue: " + ApiService.Describe(ex)); }
        ScheduleText = ScheduleClock.Describe(s, DateTime.Now);
    }

    // ---------- clipboard ----------

    private ClipboardWatcher? _clipboard;
    private int _addDialogs;   // add-download dialogs open now

    /// <summary>Whether copying a download link opens New download. Saved.</summary>
    public bool WatchClipboard
    {
        get => _clipboard?.Enabled ?? AppSettings.LoadWatchClipboard();
        set
        {
            if (_clipboard != null) _clipboard.Enabled = value;
            AppSettings.SaveWatchClipboard(value);
            OnPropertyChanged();
        }
    }

    /// <summary>Whether the browser's login (the cookies the extension sends with a page) is used for
    /// videos that need one. Saved, and sent to the engine.</summary>
    public bool BrowserLogins
    {
        get => AppSettings.LoadBrowserLogins();
        set
        {
            AppSettings.SaveBrowserLogins(value);
            OnPropertyChanged();
            _ = ApplyBrowserLoginsAsync(value);
        }
    }

    private async Task ApplyBrowserLoginsAsync(bool on)
    {
        if (_api == null) return;
        try { await _api.SetBrowserLoginsAsync(on); }
        catch (Exception ex) { ShowNotice("Could not change the browser login setting: " + ApiService.Describe(ex)); }
    }

    /// <summary>A download link was copied (in a browser or anywhere): open New download with it,
    /// unless an add-download dialog is already open or the copy was made in Fetchly itself.</summary>
    private void OnLinkCopied(string link)
    {
        if (_api == null || _downloads == null || _addDialogs > 0) return;
        var desktop = Application.Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime;
        if (desktop?.Windows.Any(w => w.IsActive) == true) return;
        using (ApiService.Because("Clipboard watcher"))
            _ = OpenDownloadDialog(link, null, alone: true);
    }

    [RelayCommand]
    private async Task Cancel()
    {
        if (SelectedRow is not { CanCancel: true } row || _api == null) return;
        using var because = ApiService.Because("Cancel download button");
        try { await _api.CancelDownloadAsync(row.Id); }
        catch (Exception ex) { ShowNotice("Could not cancel: " + ApiService.Describe(ex)); }
    }

    [RelayCommand]
    private async Task Pause()
    {
        if (SelectedRow is not { CanPause: true } row || _api == null) return;
        using var because = ApiService.Because("Pause button");
        try { await _api.PauseDownloadAsync(row.Id); }
        catch (Exception ex) { ShowNotice("Could not pause: " + ApiService.Describe(ex)); }
    }

    [RelayCommand]
    private async Task Resume()
    {
        if (SelectedRow is not { CanResume: true } row || _api == null) return;
        using var because = ApiService.Because("Resume button");
        try { await _api.ResumeDownloadAsync(row.Id); }
        catch (Exception ex) { ShowNotice("Could not resume: " + ApiService.Describe(ex)); }
    }

    /// <summary>Moves the selected waiting download in the queue: top, up, down or bottom.</summary>
    [RelayCommand]
    private async Task Move(string? to)
    {
        if (SelectedRow is not { IsWaiting: true } row || _api == null || to is not ("top" or "up" or "down" or "bottom")) return;
        using var because = ApiService.Because("Move in queue: " + to);
        try { await _api.MoveDownloadAsync(row.Id, to); }
        catch (Exception ex) { ShowNotice("Could not move it: " + ApiService.Describe(ex)); }
    }

    [RelayCommand]
    private async Task Remove()
    {
        if (SelectedRow is not { CanRemove: true } row || _api == null) return;
        using var because = ApiService.Because("Remove button (trash)");
        try { await _api.RemoveDownloadAsync(row.Id); }
        catch (Exception ex) { ShowNotice("Could not remove: " + ApiService.Describe(ex)); }
    }

    [RelayCommand]
    private void OpenFile()
    {
        if (SelectedRow is { } row) OpenRowFile(row);
    }

    /// <summary>Opens the converter for the selected finished video or sound file.</summary>
    [RelayCommand]
    private void Convert()
    {
        if (SelectedRow is not { CanConvert: true, Output: { } path } || MainWindow() is not { } owner) return;
        var vm = new Dialogs.ConvertDialog.ConvertViewModel(path);
        var w = new Dialogs.ConvertDialog.ConvertView(vm);
        w.Show(owner);
        _ = vm.LoadAsync();
    }

    /// <summary>Opens the checksum window for the selected finished download.</summary>
    [RelayCommand]
    private void Checksum()
    {
        if (SelectedRow is { IsCompleted: true, Output: { Length: > 0 } path }) OpenChecksum(path);
    }

    /// <summary>The checksum window for a file (also from the "Download complete" window).</summary>
    public static void OpenChecksum(string path)
    {
        if (MainWindow() is not { } owner) return;
        var vm = new Dialogs.ChecksumDialog.ChecksumViewModel(path);
        new Dialogs.ChecksumDialog.ChecksumView(vm).Show(owner);
        _ = vm.LoadAsync();
    }

    private void OpenRowFile(JobRowViewModel row)
    {
        if (row.IsThreat) { ShowNotice("Not opened: " + row.VirusText); return; }
        if (row.BlocksOpening) { ShowNotice("Wait a moment: the file is still being checked for viruses."); return; }
        if (row.Output is not { Length: > 0 } path || !File.Exists(path))
        {
            ShowNotice("The file is no longer where it was saved.");
            return;
        }
        Launch(new ProcessStartInfo(path) { UseShellExecute = true });
    }

    [RelayCommand]
    private void ShowInFolder()
    {
        if (SelectedRow is { } row) ShowRowInFolder(row);
    }

    private void ShowRowInFolder(JobRowViewModel row)
    {
        if (OperatingSystem.IsWindows() && row.Output is { Length: > 0 } file && File.Exists(file))
        {
            var psi = new ProcessStartInfo("explorer.exe");
            psi.ArgumentList.Add("/select," + file);
            Launch(psi);
        }
        else if (Directory.Exists(row.OutDir))
            Launch(new ProcessStartInfo(row.OutDir) { UseShellExecute = true });
        else
            ShowNotice("The download folder no longer exists.");
    }

    [RelayCommand]
    private async Task CancelAll()
    {
        if (_api == null) return;
        // The queue first, so slots freed by the running ones don't start queued downloads.
        using var because = ApiService.Because("Cancel all");
        var queued = _byId.Values.Where(r => r.IsQueued).Select(r => r.Id).ToList();
        var running = _byId.Values.Where(r => r.IsRunning).Select(r => r.Id).ToList();
        try
        {
            await Task.WhenAll(queued.Select(id => _api.CancelDownloadAsync(id)));
            await Task.WhenAll(running.Select(id => _api.CancelDownloadAsync(id)));
        }
        catch (Exception ex) { ShowNotice("Some downloads could not be cancelled: " + ApiService.Describe(ex)); }
    }

    /// <summary>Removes the finished rows (done, failed, cancelled). Saved files stay on disk.</summary>
    [RelayCommand]
    private async Task ClearFinished()
    {
        if (_api == null) return;
        using var because = ApiService.Because("Clear finished");
        var done = _byId.Values.Where(r => r.IsFinished).Select(r => r.Id).ToList();
        try { await Task.WhenAll(done.Select(id => _api.RemoveDownloadAsync(id))); }
        catch (Exception ex) { ShowNotice("Some rows could not be cleared: " + ApiService.Describe(ex)); }
    }

    /// <summary>Opens the settings window (download folder, downloads at a time, theme, tools).</summary>
    [RelayCommand]
    private async Task OpenSettings()
    {
        var owner = (Application.Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime)?.MainWindow;
        if (owner == null) return;
        var vm = new Fetchly.Dialogs.SettingsDialog.SettingsViewModel(this);
        _ = vm.LoadToolsAsync();
        await Fetchly.Dialogs.SettingsDialog.SettingsView.ShowAsync(owner, vm);
    }

    [RelayCommand]
    private void ToggleTheme()
    {
        var target = IsDarkTheme ? AppTheme.Light : AppTheme.Dark;
        var themes = App.Services?.GetService<ThemeManager>();
        if (themes != null) themes.SetTheme(target);
        else if (Application.Current is { } app)
            app.RequestedThemeVariant = target == AppTheme.Dark ? ThemeVariant.Dark : ThemeVariant.Light;
    }

    private void Launch(ProcessStartInfo psi)
    {
        try { Process.Start(psi)?.Dispose(); }
        catch (Exception ex) { ShowNotice("Could not open it: " + ex.Message); }
    }
}
