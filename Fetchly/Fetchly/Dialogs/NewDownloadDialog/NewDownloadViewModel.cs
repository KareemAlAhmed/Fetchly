using Avalonia.Media;
using Avalonia.Media.Immutable;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Dialogs.DownloadFilesDialog;
using Fetchly.Models;
using Fetchly.Settings;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.NewDownloadDialog
{
    /// <summary>What New download is opened with: one file of a scan, its qualities and the one picked.</summary>
    public sealed record NewDownloadArgs(
        string ScanId,
        string PageUrl,
        string Title,
        FileKind Kind,
        IReadOnlyList<QualityOptionViewModel> Qualities,
        QualityOptionViewModel? Selected,
        IReadOnlyList<Models.ScanSubtitle>? Subtitles = null);

    /// <summary>What New download asks the engine to do.</summary>
    public sealed record NewDownloadStart(string ScanId, string Select, string Name, string Folder, int Conns, bool Later, IReadOnlyList<string>? Subs = null, string? Queue = null);

    /// <summary>A choice in the Subtitles list: none, or one language.</summary>
    public sealed record SubtitleChoice(string? Lang, string Label)
    {
        public override string ToString() => Label;

        /// <summary>"en-orig" and "en" are both English.</summary>
        public string Base => Lang == null ? "" : Lang.EndsWith("-orig", StringComparison.Ordinal) ? Lang[..^5] : Lang;
    }

    /// <summary>A category in the picker: its dot's colour and name.</summary>
    public sealed class CategoryChoice
    {
        public CategoryChoice(Category c)
        {
            Category = c;
            Dot = new ImmutableSolidColorBrush(Color.TryParse(c.Color, out var col) ? col : Colors.Gray);
        }

        public Category Category { get; }
        public string Name => Category.Name;
        public IBrush Dot { get; }
    }

    /// <summary>
    /// The New download dialog, modelled on XDM's: the file's name, its quality, its category (which
    /// picks the folder), the folder with its free space, the size, a preview link and the connections.
    /// "Download" starts it, "Download later" adds it paused.
    /// </summary>
    public sealed partial class NewDownloadViewModel : ObservableObject
    {
        private NewDownloadArgs _args;
        private readonly Func<string, string, CancellationToken, Task<PlanResponse>> _plan;
        private readonly Func<NewDownloadStart, Task> _start;
        private CancellationTokenSource? _planCts;
        private bool _quiet;            // true while the code (not the user) sets a field
        private bool _nameEdited;       // the user typed a name: a quality change keeps it
        private bool _categoryPicked;   // the user picked a category: the plan does not change it
        private string _ext = "";

        /// <param name="plan">Asks what a download of (scanId, select) would be: name, kind, size.</param>
        /// <param name="start">Starts (or adds, for later) the download.</param>
        public NewDownloadViewModel(NewDownloadArgs args, Func<string, string, CancellationToken, Task<PlanResponse>> plan, Func<NewDownloadStart, Task> start)
        {
            _args = args;
            _plan = plan;
            _start = start;
            Qualities = args.Qualities;
            Categories = new ObservableCollection<CategoryChoice>(Settings.Categories.Load().Select(c => new CategoryChoice(c)));
            RecentFolders = AppSettings.LoadRecentFolders();
            Segments = AppSettings.LoadConnections();
            Queues = QueueChoices.List();
            SelectedQueue = QueueChoices.PreferredIn(Queues);

            _quiet = true;
            FileName = args.Title;
            SelectedCategory = ChoiceFor(Settings.Categories.ForFile(Categories.Select(c => c.Category).ToList(), KindName(args.Kind), null));
            SaveTo = SelectedCategory?.Category.FolderPath ?? AppSettings.LoadDownloadFolder();
            SelectedQuality = args.Selected ?? args.Qualities.FirstOrDefault();
            SetSubtitles(args.Subtitles);
            _quiet = false;
            UpdateFreeSpace();
            _ = RefreshPlanAsync();
        }

        /// <summary>Design-time sample.</summary>
        public NewDownloadViewModel() : this(
            new NewDownloadArgs("", "https://example.com/watch?v=1", "Stock Videos & Full HD Video Clips to Download.mp4", FileKind.Video,
                new[] { new QualityOptionViewModel(1, "1080p · MP4 · 25 MB", false), new QualityOptionViewModel(2, "720p · MP4 · 12 MB", false) }, null),
            (_, _, _) => Task.FromException<PlanResponse>(new InvalidOperationException("design time")),
            _ => Task.CompletedTask)
        {
            SizeText = "5.2 MB";
        }

        /// <summary>
        /// The dialog opened before the link was scanned (pasted, or sent from the browser): it shows
        /// the scan going on, and <see cref="Fill"/> completes it when the scan found one file.
        /// </summary>
        public static NewDownloadViewModel Scanning(string title, string pageUrl,
            Func<string, string, CancellationToken, Task<PlanResponse>> plan, Func<NewDownloadStart, Task> start)
        {
            var vm = new NewDownloadViewModel(new NewDownloadArgs("", pageUrl, title, FileKind.Video,
                Array.Empty<QualityOptionViewModel>(), null), plan, start);
            vm.IsScanning = true;
            vm.SizeText = "";
            return vm;
        }

        /// <summary>True while the link is being scanned: the fields wait, an animation runs.</summary>
        [ObservableProperty]
        [NotifyCanExecuteChangedFor(nameof(DownloadCommand), nameof(DownloadLaterCommand))]
        public partial bool IsScanning { get; set; }

        /// <summary>The scan found the file: fills in its name, qualities, kind and category, then its size.</summary>
        public void Fill(NewDownloadArgs args)
        {
            _args = args;
            Qualities = args.Qualities;
            OnPropertyChanged(nameof(HasQualities));
            OnPropertyChanged(nameof(Kind));
            OnPropertyChanged(nameof(IsVideo));
            OnPropertyChanged(nameof(IsAudio));
            OnPropertyChanged(nameof(IsImage));
            OnPropertyChanged(nameof(IsDocument));
            OnPropertyChanged(nameof(IsArchive));
            _quiet = true;
            if (!_nameEdited) FileName = args.Title;
            if (!_categoryPicked &&
                ChoiceFor(Settings.Categories.ForFile(Categories.Select(c => c.Category).ToList(), KindName(args.Kind), null)) is { } c)
            {
                SelectedCategory = c;
                SaveTo = c.Category.FolderPath;
            }
            SelectedQuality = args.Selected ?? args.Qualities.FirstOrDefault();
            SetSubtitles(args.Subtitles);
            _quiet = false;
            IsScanning = false;
            DownloadCommand.NotifyCanExecuteChanged();
            DownloadLaterCommand.NotifyCanExecuteChanged();
            _ = RefreshPlanAsync();
        }

        /// <summary>The scan failed or found nothing: say why; the dialog stays for the user to close.</summary>
        public void ScanFailed(string message)
        {
            IsScanning = false;
            Error = message;
        }

        public FileKind Kind => _args.Kind;
        public bool IsVideo => Kind == FileKind.Video;
        public bool IsAudio => Kind == FileKind.Audio;
        public bool IsImage => Kind == FileKind.Image;
        public bool IsDocument => Kind == FileKind.Document;
        public bool IsArchive => Kind == FileKind.Archive;

        // ---------- file ----------

        [ObservableProperty]
        [NotifyCanExecuteChangedFor(nameof(DownloadCommand), nameof(DownloadLaterCommand))]
        public partial string FileName { get; set; } = "";

        partial void OnFileNameChanged(string value)
        {
            if (!_quiet) _nameEdited = true;
            Error = null;
        }

        [ObservableProperty]
        public partial IReadOnlyList<QualityOptionViewModel> Qualities { get; set; }
        public bool HasQualities => Qualities.Count > 1;

        // ---------- subtitles ----------

        private static readonly SubtitleChoice NoSubtitles = new(null, "None");

        /// <summary>None, then each language the video has; automatic captions are marked.</summary>
        [ObservableProperty, NotifyPropertyChangedFor(nameof(HasSubtitles))]
        public partial IReadOnlyList<SubtitleChoice> SubtitleChoices { get; set; } = Array.Empty<SubtitleChoice>();

        [ObservableProperty] public partial SubtitleChoice? SelectedSubtitle { get; set; }

        public bool HasSubtitles => SubtitleChoices.Count > 1;

        /// <summary>Lists the video's languages and picks the one chosen last time, when it has it
        /// (written subtitles before automatic ones).</summary>
        private void SetSubtitles(IReadOnlyList<Models.ScanSubtitle>? subs)
        {
            var list = new List<SubtitleChoice> { NoSubtitles };
            foreach (var s in (subs ?? Array.Empty<Models.ScanSubtitle>()).OrderBy(s => s.Auto).ThenBy(s => Label(s), StringComparer.CurrentCultureIgnoreCase))
                list.Add(new SubtitleChoice(s.Lang, Label(s)));
            SubtitleChoices = list;
            var last = AppSettings.LoadSubtitleLang();
            SelectedSubtitle = last == "" ? NoSubtitles
                : list.FirstOrDefault(c => c.Lang == last) ?? list.FirstOrDefault(c => c.Lang != null && string.Equals(c.Base, last, StringComparison.OrdinalIgnoreCase)) ?? NoSubtitles;

            static string Label(Models.ScanSubtitle s)
            {
                var name = !string.IsNullOrWhiteSpace(s.Name) ? s.Name! : s.Lang;
                return s.Auto ? name + " (automatic)" : name;
            }
        }

        [ObservableProperty]
        public partial QualityOptionViewModel? SelectedQuality { get; set; }

        partial void OnSelectedQualityChanged(QualityOptionViewModel? value)
        {
            if (!_quiet) _ = RefreshPlanAsync();
        }

        /// <summary>The size, or "Unknown size"; "about" while only estimated.</summary>
        [ObservableProperty]
        public partial string SizeText { get; set; } = "";

        // ---------- category and folder ----------

        public ObservableCollection<CategoryChoice> Categories { get; }

        [ObservableProperty]
        public partial CategoryChoice? SelectedCategory { get; set; }

        partial void OnSelectedCategoryChanged(CategoryChoice? value)
        {
            if (_quiet || value == null) return;
            _categoryPicked = true;
            SaveTo = value.Category.FolderPath; // like XDM: the category decides the folder
        }

        [ObservableProperty]
        [NotifyCanExecuteChangedFor(nameof(DownloadCommand), nameof(DownloadLaterCommand))]
        public partial string SaveTo { get; set; } = "";

        partial void OnSaveToChanged(string value)
        {
            Error = null;
            UpdateFreeSpace();
        }

        public IReadOnlyList<string> RecentFolders { get; }
        public bool HasRecentFolders => RecentFolders.Count > 0;

        [ObservableProperty]
        public partial string FreeSpaceText { get; set; } = "";

        private void UpdateFreeSpace()
        {
            try
            {
                var root = Path.IsPathFullyQualified(SaveTo) ? Path.GetPathRoot(SaveTo) : null;
                FreeSpaceText = root != null && new DriveInfo(root) is { IsReady: true } d
                    ? "Free space " + FormatSize(d.AvailableFreeSpace)
                    : "";
            }
            catch (Exception) { FreeSpaceText = ""; }
        }

        /// <summary>Set by the window: shows a folder picker starting at the given folder; null when cancelled.</summary>
        public Func<string, Task<string?>>? PickFolder { get; set; }

        [RelayCommand]
        private async Task Browse()
        {
            if (PickFolder == null) return;
            var start = Directory.Exists(SaveTo) ? SaveTo : AppSettings.LoadDownloadFolder();
            if (await PickFolder(start) is { } dir) SaveTo = dir;
        }

        [RelayCommand]
        private void UseFolder(string dir) => SaveTo = dir;

        // A new category: typed in place, under the picker.
        [ObservableProperty]
        public partial bool IsAddingCategory { get; set; }

        [ObservableProperty]
        public partial string NewCategoryName { get; set; } = "";

        [RelayCommand]
        private void AddCategory()
        {
            NewCategoryName = "";
            IsAddingCategory = true;
        }

        [RelayCommand]
        private void ConfirmCategory()
        {
            var name = NewCategoryName.Trim();
            if (name.Length == 0) { IsAddingCategory = false; return; }
            var existing = Categories.FirstOrDefault(c => string.Equals(c.Name, name, StringComparison.OrdinalIgnoreCase));
            var choice = existing ?? new CategoryChoice(Settings.Categories.Add(name));
            if (existing == null) Categories.Add(choice);
            SelectedCategory = choice;
            IsAddingCategory = false;
        }

        [RelayCommand]
        private void CancelCategory() => IsAddingCategory = false;

        // ---------- connections ----------

        public IReadOnlyList<int> SegmentOptions { get; } = new[] { 1, 2, 4, 8, 12, 16 };

        [ObservableProperty]
        public partial int Segments { get; set; }

        // ---------- queue ----------

        /// <summary>The queues it can join: the main one, then the user's.</summary>
        public IReadOnlyList<QueueChoice> Queues { get; }
        public bool HasQueues => Queues.Count > 1;

        [ObservableProperty, NotifyPropertyChangedFor(nameof(QueueHint), nameof(HasQueueHint))]
        public partial QueueChoice? SelectedQueue { get; set; }

        /// <summary>Said under the picker when the queue chosen is stopped.</summary>
        public string QueueHint => SelectedQueue is { Running: false } ? "This queue is stopped: the download waits until you start the queue." : "";
        public bool HasQueueHint => QueueHint.Length > 0;

        // ---------- the plan: name, kind and size for the chosen quality ----------

        private async Task RefreshPlanAsync()
        {
            if (SelectedQuality == null || _args.ScanId.Length == 0) return;
            _planCts?.Cancel();
            var cts = _planCts = new CancellationTokenSource();
            try
            {
                var p = await _plan(_args.ScanId, SelectedQuality.N.ToString(CultureInfo.InvariantCulture), cts.Token);
                if (cts.IsCancellationRequested) return;
                _ext = p.Ext;
                _quiet = true;
                if (!_nameEdited) FileName = p.Name;
                if (!_categoryPicked)
                {
                    var c = ChoiceFor(Settings.Categories.ForFile(Categories.Select(x => x.Category).ToList(), p.Kind, p.Ext));
                    if (c != null && c != SelectedCategory)
                    {
                        SelectedCategory = c;
                        SaveTo = c.Category.FolderPath;
                    }
                }
                _quiet = false;
                SizeText = p.Size > 0 ? (p.SizeKnown ? "" : "about ") + FormatSize(p.Size) : "Unknown size";
            }
            catch (OperationCanceledException) { }
            catch (Exception ex) { if (!cts.IsCancellationRequested) Error = Fetchly.Service.ApiService.Describe(ex); }
            finally { _quiet = false; }
        }

        // ---------- preview, start, close ----------

        /// <summary>Opens the page (or file) in the browser, to check it is the right one.</summary>
        [RelayCommand]
        private void Preview()
        {
            if (!Uri.TryCreate(_args.PageUrl, UriKind.Absolute, out var u) || (u.Scheme != Uri.UriSchemeHttp && u.Scheme != Uri.UriSchemeHttps)) return;
            try { Process.Start(new ProcessStartInfo(u.AbsoluteUri) { UseShellExecute = true })?.Dispose(); }
            catch (Exception) { }
        }

        [ObservableProperty]
        [NotifyPropertyChangedFor(nameof(HasError))]
        public partial string? Error { get; set; }

        public bool HasError => !string.IsNullOrEmpty(Error);

        [ObservableProperty]
        [NotifyCanExecuteChangedFor(nameof(DownloadCommand), nameof(DownloadLaterCommand))]
        public partial bool IsStarting { get; set; }

        private bool CanStart() => !IsStarting && !IsScanning && FileName.Trim().Length > 0 && SaveTo.Trim().Length > 0 && SelectedQuality != null;

        [RelayCommand(CanExecute = nameof(CanStart))]
        private Task Download() => StartAsync(later: false);

        [RelayCommand(CanExecute = nameof(CanStart))]
        private Task DownloadLater() => StartAsync(later: true);

        /// <summary>When the window opened, and when a key that presses buttons (Enter, Space) was last
        /// pressed in it: the activity log says how Download was pressed, and how soon.</summary>
        public DateTime OpenedAt { get; set; } = DateTime.UtcNow;
        public DateTime LastKeyAt { get; set; }
        public DateTime LastPointerAt { get; set; }
        public string LastPointerKind { get; set; } = "";

        private string HowPressed(bool later)
        {
            var now = DateTime.UtcNow;
            var how = (now - LastKeyAt).TotalSeconds < 0.6 ? "Enter or Space key"
                : (now - LastPointerAt).TotalSeconds < 3 ? LastPointerKind.ToLowerInvariant() + " click"
                : "pressed with no key or click in the window, via " + Fetchly.Service.ApiService.InputPath();
            return $"New download: {(later ? "Download later" : "Download")} ({how}, {(now - OpenedAt).TotalSeconds:0.0} s after it opened)";
        }

        private async Task StartAsync(bool later)
        {
        using var because = Fetchly.Service.ApiService.Because(HowPressed(later));
            var folder = SaveTo.Trim();
            if (!Path.IsPathFullyQualified(folder))
            {
                Error = "Choose a full folder path, like D:\\Downloads.";
                return;
            }
            if (File.Exists(folder))
            {
                Error = "That is a file, not a folder.";
                return;
            }
            IsStarting = true;
            Error = null;
            try
            {
                var name = FileName.Trim();
                var sub = HasSubtitles ? SelectedSubtitle : null;
                await _start(new NewDownloadStart(_args.ScanId, SelectedQuality!.N.ToString(CultureInfo.InvariantCulture),
                    name, folder, Segments, later, sub?.Lang is { } lang ? new[] { lang } : null, SelectedQueue?.Id));
                AppSettings.AddRecentFolder(folder);
                if (sub != null) AppSettings.SaveSubtitleLang(sub.Base);   // None is remembered too
                Closed?.Invoke(true);
            }
            catch (OperationCanceledException) { /* "file already there" answered Cancel: stay, to change the name */ }
            catch (Exception ex) { Error = Fetchly.Service.ApiService.Describe(ex); }
            finally { IsStarting = false; }
        }

        /// <summary>The dialog closes: true when a download was started or added.</summary>
        public event Action<bool>? Closed;

        [RelayCommand]
        private void Cancel() => Closed?.Invoke(false);

        /// <summary>The scan found several files: this dialog gives way to the list.</summary>
        public void GiveWayToList() => Closed?.Invoke(false);

        public void CancelPlan() => _planCts?.Cancel();

        // ---------- helpers ----------

        private CategoryChoice? ChoiceFor(Category c) => Categories.FirstOrDefault(x => x.Category.Id == c.Id);

        private static string KindName(FileKind k) => k switch
        {
            FileKind.Video => "video",
            FileKind.Audio => "audio",
            FileKind.Archive => "archive",
            FileKind.Document => "document",
            _ => "",
        };

        internal static string FormatSize(long bytes)
        {
            var inv = CultureInfo.InvariantCulture;
            if (bytes >= 1L << 30) return (bytes / (double)(1L << 30)).ToString("0.0", inv) + " GB";
            if (bytes >= 1L << 20) return (bytes / (double)(1L << 20)).ToString("0.0", inv) + " MB";
            if (bytes >= 1L << 10) return (bytes / 1024.0).ToString("0", inv) + " KB";
            return bytes.ToString(inv) + " B";
        }
    }
}
