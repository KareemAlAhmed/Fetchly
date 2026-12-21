using Avalonia.Media;
using Avalonia.Media.Immutable;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Services;
using Fetchly.Settings;
using Fetchly.ViewModels;
using Microsoft.Extensions.DependencyInjection;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.SettingsDialog
{
    /// <summary>A theme the user can pick, with the words shown for it.</summary>
    public sealed record ThemeOption(AppTheme Value, string Label)
    {
        public override string ToString() => Label;
    }

    /// <summary>One category in Settings: its dot, name and folder, which can be changed.</summary>
    public sealed partial class CategoryRowViewModel : ObservableObject
    {
        private readonly SettingsViewModel _owner;

        public CategoryRowViewModel(Category c, SettingsViewModel owner)
        {
            Category = c;
            _owner = owner;
            Dot = new ImmutableSolidColorBrush(Color.TryParse(c.Color, out var col) ? col : Colors.Gray);
        }

        public Category Category { get; }
        public string Name => Category.Name;
        public IBrush Dot { get; }
        public string FolderPath => Category.FolderPath;
        public bool HasOwnFolder => !string.IsNullOrWhiteSpace(Category.Folder);
        public bool CanRemove => !Category.BuiltIn;

        public void Refresh()
        {
            OnPropertyChanged(nameof(FolderPath));
            OnPropertyChanged(nameof(HasOwnFolder));
        }

        [RelayCommand]
        private Task Change() => _owner.PickCategoryFolder(this);

        [RelayCommand]
        private void Reset()
        {
            Category.Folder = "";
            _owner.SaveCategories();
        }

        [RelayCommand]
        private void Remove() => _owner.RemoveCategory(this);
    }

    /// <summary>
    /// The settings window: download folder, downloads at a time, theme, and the bundled tools.
    /// Every change applies and is saved at once; there is no OK/Cancel.
    /// </summary>
    public partial class SettingsViewModel : ViewModelBase
    {
        public SettingsViewModel() : this(new MainViewModel()) { }   // designer

        public SettingsViewModel(MainViewModel main)
        {
            Main = main;
            DownloadFolder = AppSettings.LoadDownloadFolder();
            var onExists = AppSettings.LoadOnExists();
            OnExists = OnExistsOptions.First(o => o.Mode == onExists);
            var current = AppSettings.LoadTheme();
            Theme = ThemeOptions.FirstOrDefault(o => o.Value == current) ?? ThemeOptions[0];
            LoadCategories();
            LoadSchedule();
            LoadProxy();
            LoadVirusCheck();
        }

        // ---------- virus check ----------

        [ObservableProperty] public partial bool VirusOff { get; set; }
        [ObservableProperty] public partial bool VirusWindows { get; set; }
        [ObservableProperty] public partial bool VirusProgram { get; set; }
        [ObservableProperty] public partial string VirusProgramPath { get; set; } = "";
        [ObservableProperty] public partial string VirusArgs { get; set; } = "";
        [ObservableProperty] public partial string? VirusProblem { get; set; }

        /// <summary>Set by the window: the system file picker for the scanner program.</summary>
        public Func<Task<string?>>? PickProgram { get; set; }

        private bool _loadingVirus;

        private void LoadVirusCheck()
        {
            _loadingVirus = true;
            var mode = AppSettings.LoadVirusCheck();
            VirusOff = mode == Services.VirusCheckMode.Off;
            VirusWindows = mode == Services.VirusCheckMode.Windows;
            VirusProgram = mode == Services.VirusCheckMode.Program;
            VirusProgramPath = AppSettings.LoadVirusProgram();
            VirusArgs = AppSettings.LoadVirusArgs();
            _loadingVirus = false;
            CheckVirusProgram();
        }

        partial void OnVirusOffChanged(bool value) { if (value && !_loadingVirus) AppSettings.SaveVirusCheck(Services.VirusCheckMode.Off); CheckVirusProgram(); }
        partial void OnVirusWindowsChanged(bool value) { if (value && !_loadingVirus) AppSettings.SaveVirusCheck(Services.VirusCheckMode.Windows); CheckVirusProgram(); }
        partial void OnVirusProgramChanged(bool value) { if (value && !_loadingVirus) AppSettings.SaveVirusCheck(Services.VirusCheckMode.Program); CheckVirusProgram(); }
        partial void OnVirusProgramPathChanged(string value) { if (!_loadingVirus) AppSettings.SaveVirusProgram(value); CheckVirusProgram(); }
        partial void OnVirusArgsChanged(string value) { if (!_loadingVirus) AppSettings.SaveVirusArgs(value); }

        private void CheckVirusProgram()
        {
            var p = VirusProgramPath.Trim();
            VirusProblem = !VirusProgram ? null
                : p.Length == 0 ? "Choose the scanner program: until then, downloads are not checked."
                : !File.Exists(p) ? "There is no program at that path: downloads are not checked."
                : null;
        }

        [RelayCommand]
        private async Task BrowseVirusProgram()
        {
            if (PickProgram == null) return;
            if (await PickProgram() is { Length: > 0 } path) VirusProgramPath = path;
        }

        // ---------- proxy ----------

        public IReadOnlyList<string> ProxyTypes { get; } = new[] { "HTTP", "SOCKS5" };

        [ObservableProperty] public partial bool ProxySystem { get; set; }
        [ObservableProperty] public partial bool ProxyNone { get; set; }
        [ObservableProperty] public partial bool ProxyManual { get; set; }
        [ObservableProperty] public partial string ProxyType { get; set; } = "HTTP";
        [ObservableProperty] public partial string ProxyHost { get; set; } = "";
        [ObservableProperty] public partial string ProxyPort { get; set; } = "";
        [ObservableProperty] public partial string ProxyUser { get; set; } = "";
        [ObservableProperty] public partial string ProxyPassword { get; set; } = "";
        [ObservableProperty, NotifyPropertyChangedFor(nameof(ProxyError), nameof(ProxyInfo))] public partial string? ProxyStatus { get; set; }
        [ObservableProperty, NotifyPropertyChangedFor(nameof(ProxyError), nameof(ProxyInfo))] public partial bool ProxyStatusIsError { get; set; }
        public string? ProxyError => ProxyStatusIsError ? ProxyStatus : null;
        public string? ProxyInfo => ProxyStatusIsError ? null : ProxyStatus;

        /// <summary>What "Use the Windows proxy settings" means on this PC right now.</summary>
        public string SystemProxyText => AppSettings.SystemProxy() is { } u
            ? $"Windows uses {u.Authority} now."
            : "Windows uses no proxy now (or one Fetchly cannot use).";

        private bool _loadingProxy;

        private void LoadProxy()
        {
            _loadingProxy = true;
            var c = AppSettings.LoadProxy();
            ProxySystem = c.Mode == ProxyMode.System;
            ProxyNone = c.Mode == ProxyMode.None;
            ProxyManual = c.Mode == ProxyMode.Manual;
            ProxyType = c.Type == "socks5" ? "SOCKS5" : "HTTP";
            ProxyHost = c.Host;
            ProxyPort = c.Port > 0 ? c.Port.ToString(System.Globalization.CultureInfo.InvariantCulture) : "";
            ProxyUser = c.User;
            ProxyPassword = c.Password;
            if (c.Problem() is { } problem) { ProxyStatus = problem + " Until then, downloads go direct."; ProxyStatusIsError = true; }
            _loadingProxy = false;
        }

        // The mode applies at once; the fields of "this proxy" apply with its Apply button.
        partial void OnProxySystemChanged(bool value) { if (value && !_loadingProxy) _ = ApplyProxyAsync(); }
        partial void OnProxyNoneChanged(bool value) { if (value && !_loadingProxy) _ = ApplyProxyAsync(); }
        partial void OnProxyManualChanged(bool value)
        {
            if (!value || _loadingProxy) return;
            // Nothing typed yet: wait for the fields and Apply.
            if (ProxyHost.Trim().Length == 0) { ProxyStatus = "Type the proxy's address and port, then Apply."; ProxyStatusIsError = false; }
            else _ = ApplyProxyAsync();
        }

        private ProxyChoice CurrentProxy()
        {
            var mode = ProxyManual ? ProxyMode.Manual : ProxyNone ? ProxyMode.None : ProxyMode.System;
            int.TryParse(ProxyPort.Trim(), System.Globalization.NumberStyles.None, System.Globalization.CultureInfo.InvariantCulture, out var port);
            return new ProxyChoice(mode, ProxyType == "SOCKS5" ? "socks5" : "http", ProxyHost.Trim(), port, ProxyUser.Trim(), ProxyPassword);
        }

        [RelayCommand]
        private Task ApplyProxy() => ApplyProxyAsync();

        private async Task ApplyProxyAsync()
        {
            var c = CurrentProxy();
            if (c.Problem() is { } problem)
            {
                ProxyStatus = problem;
                ProxyStatusIsError = true;
                return;   // not saved: the last good choice stays in use
            }
            AppSettings.SaveProxy(c);
            var error = await Main.ApplyProxyAsync(AppSettings.EngineProxy(c));
            if (error != null)
            {
                ProxyStatus = "Saved, but the download service did not take it: " + error;
                ProxyStatusIsError = true;
                return;
            }
            ProxyStatusIsError = false;
            ProxyStatus = c.Mode switch
            {
                ProxyMode.None => "Downloads connect directly.",
                ProxyMode.System => AppSettings.SystemProxy() is { } u ? $"Downloads go through {u.Authority}, as Windows does." : "Windows uses no proxy, so downloads connect directly.",
                _ => $"Downloads go through {c.Host.Trim()}:{c.Port} ({ProxyType}).",
            };
            OnPropertyChanged(nameof(SystemProxyText));
        }

        // ---------- categories ----------

        public ObservableCollection<CategoryRowViewModel> Categories { get; } = new();

        [ObservableProperty] public partial string NewCategoryName { get; set; } = "";

        private void LoadCategories()
        {
            Categories.Clear();
            foreach (var c in Settings.Categories.Load()) Categories.Add(new CategoryRowViewModel(c, this));
        }

        internal void SaveCategories()
        {
            Settings.Categories.Save(Categories.Select(r => r.Category));
            foreach (var r in Categories) r.Refresh();
        }

        internal async Task PickCategoryFolder(CategoryRowViewModel row)
        {
            if (PickFolder == null) return;
            var start = Directory.Exists(row.FolderPath) ? row.FolderPath : DownloadFolder;
            if (await PickFolder(start) is not { } dir || !Path.IsPathFullyQualified(dir)) return;
            row.Category.Folder = dir;
            SaveCategories();
        }

        internal void RemoveCategory(CategoryRowViewModel row)
        {
            if (row.Category.BuiltIn) return;
            Categories.Remove(row);
            SaveCategories();
        }

        [RelayCommand]
        private void AddCategory()
        {
            var name = NewCategoryName.Trim();
            if (name.Length == 0 || Categories.Any(r => string.Equals(r.Name, name, StringComparison.OrdinalIgnoreCase))) return;
            Settings.Categories.Add(name);
            NewCategoryName = "";
            LoadCategories();
        }

        /// <summary>The main window's state: "downloads at a time" and the tools status are shared with it.</summary>
        public MainViewModel Main { get; }

        /// <summary>Raised when the window should close.</summary>
        public event Action? Closed;

        /// <summary>Set by the window: shows a folder picker starting at the given folder; null when cancelled.</summary>
        public Func<string, Task<string?>>? PickFolder { get; set; }

        // ---------- download folder ----------

        [ObservableProperty, NotifyPropertyChangedFor(nameof(IsDefaultFolder))]
        public partial string DownloadFolder { get; set; } = "";

        public bool IsDefaultFolder => string.Equals(
            Path.TrimEndingDirectorySeparator(DownloadFolder),
            Path.TrimEndingDirectorySeparator(AppSettings.DefaultDownloadFolder), StringComparison.OrdinalIgnoreCase);

        [ObservableProperty] public partial string? FolderError { get; set; }

        [RelayCommand]
        private async Task ChangeFolder()
        {
            if (PickFolder == null) return;
            var dir = await PickFolder(DownloadFolder);
            if (dir != null) SetFolder(dir);
        }

        [RelayCommand]
        private void UseDefaultFolder() => SetFolder(AppSettings.DefaultDownloadFolder);

        private void SetFolder(string dir)
        {
            if (!Path.IsPathFullyQualified(dir))
            {
                FolderError = "Choose a folder on this computer.";
                return;
            }
            FolderError = null;
            DownloadFolder = dir;
            AppSettings.SaveDownloadFolder(dir);   // new downloads use it; running ones keep their folder
            foreach (var r in Categories) r.Refresh();   // their default folders live inside it
        }

        [RelayCommand]
        private void OpenFolder()
        {
            try
            {
                Directory.CreateDirectory(DownloadFolder);
                Process.Start(new ProcessStartInfo(DownloadFolder) { UseShellExecute = true })?.Dispose();
            }
            catch (Exception ex) { FolderError = "Could not open the folder: " + ex.Message; }
        }

        // ---------- connections per download ----------

        public IReadOnlyList<int> ConnectionOptions { get; } = new[] { 1, 2, 4, 8, 12, 16 };

        /// <summary>Connections one new download opens; running downloads keep theirs.</summary>
        [ObservableProperty] public partial int Connections { get; set; } = AppSettings.LoadConnections();
        partial void OnConnectionsChanged(int value) => AppSettings.SaveConnections(value);

        /// <summary>What a new download does when a file of that name is already in the folder.</summary>
        public sealed record OnExistsOption(string Mode, string Label)
        {
            public override string ToString() => Label;
        }

        public IReadOnlyList<OnExistsOption> OnExistsOptions { get; } = new OnExistsOption[]
        {
            new("rename", "Add a number"),
            new("overwrite", "Overwrite"),
            new("ask", "Ask me"),
        };

        [ObservableProperty] public partial OnExistsOption? OnExists { get; set; }
        partial void OnOnExistsChanged(OnExistsOption? value) { if (value != null) AppSettings.SaveOnExists(value.Mode); }

        // ---------- progress and "download complete" windows ----------

        [ObservableProperty] public partial bool ShowProgress { get; set; } = AppSettings.LoadShowProgress();
        partial void OnShowProgressChanged(bool value) => AppSettings.SaveShowProgress(value);

        [ObservableProperty] public partial bool ShowComplete { get; set; } = AppSettings.LoadShowComplete();
        partial void OnShowCompleteChanged(bool value) => AppSettings.SaveShowComplete(value);

        // ---------- schedule ----------

        /// <summary>One day in the schedule: its short name and whether the queue starts on it.</summary>
        public sealed partial class DayOption : ObservableObject
        {
            private readonly Action _changed;
            public DayOption(DayOfWeek day, bool on, Action changed)
            {
                Day = day;
                IsOn = on;
                _changed = changed;
            }
            public DayOfWeek Day { get; }
            public string Label => System.Globalization.CultureInfo.CurrentCulture.DateTimeFormat.GetAbbreviatedDayName(Day);
            [ObservableProperty] public partial bool IsOn { get; set; }
            partial void OnIsOnChanged(bool value) => _changed?.Invoke();
        }

        private bool _loadingSchedule;

        private void LoadSchedule()
        {
            _loadingSchedule = true;
            var s = AppSettings.LoadSchedule();
            ScheduleOn = s.On;
            ScheduleStart = s.Start;
            ScheduleStop = s.Stop ?? "";
            // Monday first, as Windows shows weeks here.
            var order = new[] { DayOfWeek.Monday, DayOfWeek.Tuesday, DayOfWeek.Wednesday, DayOfWeek.Thursday, DayOfWeek.Friday, DayOfWeek.Saturday, DayOfWeek.Sunday };
            Days = order.Select(d => new DayOption(d, s.RunsOn(d), SaveSchedule)).ToArray();
            AfterRun = AfterRunOptions.FirstOrDefault(o => o.Action == s.AfterRun) ?? AfterRunOptions[0];
            _loadingSchedule = false;
        }

        [ObservableProperty] public partial bool ScheduleOn { get; set; }
        [ObservableProperty] public partial string ScheduleStart { get; set; } = "02:00";
        [ObservableProperty] public partial string ScheduleStop { get; set; } = "";
        [ObservableProperty] public partial string? ScheduleError { get; set; }
        public IReadOnlyList<DayOption> Days { get; private set; } = Array.Empty<DayOption>();

        public IReadOnlyList<MainViewModel.WhenDoneOption> AfterRunOptions => Main.WhenDoneOptions;
        [ObservableProperty] public partial MainViewModel.WhenDoneOption? AfterRun { get; set; }

        partial void OnScheduleOnChanged(bool value) => SaveSchedule();
        partial void OnScheduleStartChanged(string value) => SaveSchedule();
        partial void OnScheduleStopChanged(string value) => SaveSchedule();
        partial void OnAfterRunChanged(MainViewModel.WhenDoneOption? value) => SaveSchedule();

        /// <summary>Saves the schedule when it is valid, and says what is wrong when it is not.</summary>
        private void SaveSchedule()
        {
            if (_loadingSchedule) return;
            if (!Schedule.TryParseTime(ScheduleStart, out var start))
            {
                ScheduleError = "Write the start time as hours:minutes, for example 02:00 or 23:30.";
                return;
            }
            var stop = ScheduleStop.Trim();
            if (stop.Length > 0 && !Schedule.TryParseTime(stop, out _))
            {
                ScheduleError = "Write the stop time as hours:minutes, or leave it empty to let downloads run until they finish.";
                return;
            }
            if (stop.Length > 0 && Schedule.TryParseTime(stop, out var b) && b == start)
            {
                ScheduleError = "The stop time must differ from the start time.";
                return;
            }
            var days = Days.Where(d => d.IsOn).Aggregate(0, (m, d) => m | 1 << (int)d.Day);
            ScheduleError = ScheduleOn && days == 0 ? "Choose at least one day." : null;
            AppSettings.SaveSchedule(new Schedule
            {
                On = ScheduleOn,
                Start = start.ToString(@"hh\:mm"),
                Stop = stop.Length > 0 && Schedule.TryParseTime(stop, out var s) ? s.ToString(@"hh\:mm") : null,
                Days = days,
                AfterRun = AfterRun?.Action ?? WhenDoneAction.Nothing,
            });
            Main.ScheduleChanged();
        }

        // ---------- theme ----------

        public IReadOnlyList<ThemeOption> ThemeOptions { get; } = new[]
        {
            new ThemeOption(AppTheme.System, "Same as Windows"),
            new ThemeOption(AppTheme.Light, "Light"),
            new ThemeOption(AppTheme.Dark, "Dark"),
        };

        [ObservableProperty] public partial ThemeOption? Theme { get; set; }

        partial void OnThemeChanged(ThemeOption? oldValue, ThemeOption? newValue)
        {
            if (newValue == null || oldValue == null) return;   // the first assignment only shows the saved one
            App.Services?.GetService<ThemeManager>()?.SetTheme(newValue.Value);
        }

        /// <summary>"Fetchly 1.0.0": the version set in Fetchly.csproj.</summary>
        public string AppVersion { get; } = "Fetchly " + (
            System.Reflection.Assembly.GetEntryAssembly()?
                .GetCustomAttributes(typeof(System.Reflection.AssemblyInformationalVersionAttribute), false)
                .OfType<System.Reflection.AssemblyInformationalVersionAttribute>().FirstOrDefault()?
                .InformationalVersion.Split('+')[0] ?? "");

        // ---------- Fetchly's own updates ----------

        public string AppVersionText => "Version " + Services.AppUpdater.Current.ToString(3);

        [ObservableProperty] public partial string AppUpdateStatus { get; set; } = AppUpdateStatusNow();
        [ObservableProperty, NotifyCanExecuteChangedFor(nameof(CheckAppUpdateCommand))] public partial bool IsCheckingApp { get; set; }
        [ObservableProperty] public partial double AppUpdateProgress { get; set; }
        [ObservableProperty] public partial bool AppUpdateIndeterminate { get; set; } = true;

        // ── Startup and the tray ──

    [ObservableProperty] public partial bool StartWithWindows { get; set; } = AppSettings.Autostart.Wanted;
    [ObservableProperty] public partial string StartWithWindowsError { get; set; } = "";
    partial void OnStartWithWindowsChanged(bool value)
    {
        try { AppSettings.Autostart.Set(value); StartWithWindowsError = ""; }
        catch (Exception ex) { StartWithWindowsError = "Windows did not take the change: " + ex.Message; }
    }

    [ObservableProperty] public partial bool CloseToTray { get; set; } = AppSettings.LoadCloseToTray();
    partial void OnCloseToTrayChanged(bool value) => AppSettings.SaveCloseToTray(value);

    [ObservableProperty] public partial bool AppAutoUpdate { get; set; } = AppSettings.LoadAppAutoUpdate();
        partial void OnAppAutoUpdateChanged(bool value) => AppSettings.SaveAppAutoUpdate(value);

        private static string AppUpdateStatusNow()
        {
            if (!Services.AppUpdater.Configured) return "Updates are not published yet: the address Fetchly checks is not set.";
            return AppSettings.LoadAppUpdateLastCheck() switch
            {
                null => "Not checked for updates yet.",
                var t when t.Value.ToLocalTime().Date == DateTime.Today => "Checked for updates today at " + t.Value.ToLocalTime().ToString("t"),
                var t => "Last checked for updates on " + t.Value.ToLocalTime().ToString("d"),
            };
        }

        private bool CanCheckAppUpdate() => !IsCheckingApp;

        [RelayCommand(CanExecute = nameof(CanCheckAppUpdate))]
        private async Task CheckAppUpdate()
        {
            IsCheckingApp = true;
            AppUpdateIndeterminate = true;
            AppUpdateStatus = "Checking for a newer Fetchly…";
            try
            {
                // Progress arrives a moment late (posted): once the check is over it must not overwrite the result.
                var over = false;
                var progress = new Progress<double>(p => { if (over) return; AppUpdateIndeterminate = false; AppUpdateProgress = p; AppUpdateStatus = $"Downloading the update… {p:P0}"; });
                try { AppUpdateStatus = await Main.CheckAppUpdateAsync(progress); }
                finally { over = true; }
            }
            catch (Exception ex) { AppUpdateStatus = "Could not check for updates: " + (ex is System.Net.Http.HttpRequestException ? "no connection to the update site." : ex.Message); }
            finally { IsCheckingApp = false; }
        }

        // ---------- tools ----------

        [ObservableProperty] public partial string YtDlpVersion { get; set; } = "Checking the version…";
        [ObservableProperty] public partial string? UpdateStatus { get; set; }
        [ObservableProperty, NotifyCanExecuteChangedFor(nameof(CheckForUpdatesCommand))]
        public partial bool IsUpdating { get; set; }

        [ObservableProperty] public partial bool AutoUpdate { get; set; } = AppSettings.LoadYtDlpAutoUpdate();
        partial void OnAutoUpdateChanged(bool value) => AppSettings.SaveYtDlpAutoUpdate(value);

        /// <summary>Fills in the version and when it was last checked; called when the window opens.</summary>
        public async Task LoadToolsAsync()
        {
            var v = await YtDlpTool.GetVersionAsync();
            YtDlpVersion = v == null ? "Version unknown" : "Version " + v;
            UpdateStatus ??= LastCheckedText();
        }

        private static string LastCheckedText() => AppSettings.LoadYtDlpLastCheck() switch
        {
            null => "Not checked for updates yet.",
            var t when DateTime.UtcNow - t.Value < TimeSpan.FromMinutes(1) => "Checked for updates just now.",
            var t when t.Value.ToLocalTime().Date == DateTime.Today => "Checked for updates today at " + t.Value.ToLocalTime().ToString("t"),
            var t => "Last checked for updates on " + t.Value.ToLocalTime().ToString("d"),
        };

        private bool CanCheckForUpdates() => !IsUpdating;

        [RelayCommand(CanExecute = nameof(CanCheckForUpdates))]
        private async Task CheckForUpdates()
        {
            IsUpdating = true;
            UpdateStatus = "Checking for a newer yt-dlp… (a download, if there is one, can take a minute)";
            try
            {
                var r = await YtDlpTool.UpdateAsync();
                UpdateStatus = r.Message;
                if (r.Version != null) YtDlpVersion = "Version " + r.Version;
            }
            finally { IsUpdating = false; }
        }

        [RelayCommand]
        private void OpenLicenses()
        {
            var dir = Path.Combine(AppContext.BaseDirectory, "core", "licenses");
            if (!Directory.Exists(dir)) return;
            try { Process.Start(new ProcessStartInfo(dir) { UseShellExecute = true })?.Dispose(); }
            catch (Exception) { }
        }

        /// <summary>Shows the activity log in Explorer (selected), or its folder if it is not there yet.</summary>
        [RelayCommand]
        private void OpenActivityLog()
        {
            var file = Fetchly.Service.ApiService.ActivityLogPath;
            var dir = Path.GetDirectoryName(file)!;
            try
            {
                Directory.CreateDirectory(dir);
                var psi = File.Exists(file)
                    ? new ProcessStartInfo("explorer.exe", "/select,\"" + file + "\"")
                    : new ProcessStartInfo(dir) { UseShellExecute = true };
                Process.Start(psi)?.Dispose();
            }
            catch (Exception) { }
        }

        // ---------- browser extension ----------

        /// <summary>The folder of the browser extension, for loading it unpacked: next to the app
        /// when installed, or the project's browser-extension folder when run from the source.</summary>
        public string ExtensionFolder { get; } = FindExtensionFolder();

        private static string FindExtensionFolder()
        {
            var installed = Path.Combine(AppContext.BaseDirectory, "browser-extension");
            for (var dir = new DirectoryInfo(AppContext.BaseDirectory); dir != null; dir = dir.Parent)
            {
                var candidate = Path.Combine(dir.FullName, "browser-extension");
                if (File.Exists(Path.Combine(candidate, "manifest.json"))) return candidate;
            }
            return installed;
        }

        [RelayCommand]
        private void OpenExtensionFolder()
        {
            if (!Directory.Exists(ExtensionFolder)) return;
            try { Process.Start(new ProcessStartInfo(ExtensionFolder) { UseShellExecute = true })?.Dispose(); }
            catch (Exception) { }
        }

        // ── Browser logins for pasted links (pairing with the extension) ──

        /// <summary>True while a code is set (the engine and the extension share it).</summary>
        [ObservableProperty, NotifyPropertyChangedFor(nameof(PairButtonText))]
        public partial bool IsPaired { get; set; } = AppSettings.LoadPairingCode().Length > 0;

        /// <summary>The code just made, shown until the window closes (then never again: make a new one).</summary>
        [ObservableProperty, NotifyPropertyChangedFor(nameof(HasNewCode))]
        public partial string NewCode { get; set; } = "";
        public bool HasNewCode => NewCode.Length > 0;

        [ObservableProperty] public partial string BridgeText { get; set; } = "";
        [ObservableProperty] public partial bool BridgeConnected { get; set; }

        public string PairButtonText => IsPaired ? "New code" : "Pair with the browser";

        /// <summary>Set by the window: puts text on the clipboard.</summary>
        public Func<string, Task>? CopyText { get; set; }

        private Avalonia.Threading.DispatcherTimer? _bridgeTimer;

        /// <summary>Called by the window while it is open: the status follows the browser connecting.</summary>
        public void WatchBridge(bool on)
        {
            _bridgeTimer?.Stop();
            _bridgeTimer = null;
            if (!on) return;
            _bridgeTimer = new Avalonia.Threading.DispatcherTimer { Interval = TimeSpan.FromSeconds(1.5) };
            _bridgeTimer.Tick += async (_, _) => await RefreshBridgeAsync();
            _bridgeTimer.Start();
            _ = RefreshBridgeAsync();
        }

        private async Task RefreshBridgeAsync()
        {
            var status = IsPaired ? await Main.BridgeStatusAsync() : "off";
            BridgeConnected = status == "connected";
            BridgeText = status switch
            {
                "connected" => "Paired: the browser is connected.",
                "waiting" => HasNewCode
                    ? "Waiting for the browser: paste this code in the extension (Fetchly's toolbar button → Logins for links pasted in Fetchly → Pair)."
                    : "Paired, but the browser is not connected: open the browser (with the Fetchly extension, version 1.0.5 or later).",
                _ => IsPaired ? "Paired." : "Not paired: links you paste are fetched without a login.",
            };
        }

        [RelayCommand]
        private async Task Pair()
        {
            var code = AppSettings.NewPairingCode();
            if (await Main.ApplyPairingAsync(code) is { } error) { BridgeText = "Could not pair: " + error; return; }
            AppSettings.SavePairingCode(code);
            NewCode = code;
            IsPaired = true;
            await RefreshBridgeAsync();
        }

        [RelayCommand]
        private async Task Unpair()
        {
            if (await Main.ApplyPairingAsync("") is { } error) { BridgeText = "Could not unpair: " + error; return; }
            AppSettings.SavePairingCode("");
            NewCode = "";
            IsPaired = false;
            await RefreshBridgeAsync();
        }

        [RelayCommand]
        private async Task CopyCode()
        {
            if (CopyText != null && NewCode.Length > 0) await CopyText(NewCode);
        }

        [RelayCommand]
        private void Close() => Closed?.Invoke();
    }
}
