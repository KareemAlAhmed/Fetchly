using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Models;
using Fetchly.ViewModels;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.ComponentModel;
using System.Globalization;
using System.Linq;
using System.Runtime.CompilerServices;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Input;
using Fetchly.Dialogs.NewDownloadDialog;
using Fetchly.Settings;

namespace Fetchly.Dialogs.DownloadFilesDialog
{
    public enum FileKind { Video, Audio, Image, Document, Archive }

    /// <summary>One choice in a row's quality picker, e.g. "1080p · MP4 · 412 MB".</summary>
    public sealed class QualityOptionViewModel
    {
        public QualityOptionViewModel(int n, string display, bool videoOnly, string? format = null)
        {
            N = n;
            Display = display;
            VideoOnly = videoOnly;
            Format = format ?? "";
        }

        /// <summary>The file's format ("mp4", "pdf"...), to pick a category; may be empty.</summary>
        public string Format { get; }

        /// <summary>The server's row number; this is what you send as "select".</summary>
        public int N { get; }
        public string Display { get; }
        public bool VideoOnly { get; }
    }

    /// <summary>One file found on the page (an "item" in the scan response).</summary>
    public sealed partial class FileRowViewModel : ObservableObject
    {
        private readonly Action<FileRowViewModel> _download;

        public FileRowViewModel(string name, FileKind kind, IReadOnlyList<QualityOptionViewModel> options,
            QualityOptionViewModel? selected, Action<FileRowViewModel> download, string engineKind = "")
        {
            Name = name;
            Kind = kind;
            EngineKind = engineKind;
            Options = options;
            _download = download;
            Selected = selected ?? options.FirstOrDefault();
        }

        public string Name { get; }
        public FileKind Kind { get; }

        /// <summary>Set by the list: told when the tick or the started state changes, to recount.</summary>
        public Action? Changed { get; set; }

        /// <summary>Ticked rows are what "Download selected" starts. All are ticked at first.</summary>
        [ObservableProperty]
        private bool _isChecked = true;

        /// <summary>False while a type filter hides the row.</summary>
        [ObservableProperty]
        private bool _isShown = true;

        partial void OnIsCheckedChanged(bool value) => Changed?.Invoke();
        partial void OnIsStartedChanged(bool value) => Changed?.Invoke();

        /// <summary>The row's type, in words: its group in the type filters.</summary>
        public string Group => GroupOf(EngineKind, Kind);

        public Avalonia.Media.Geometry Icon => Fetchly.Controls.Icons.ForKind(string.IsNullOrEmpty(EngineKind) ? Kind.ToString().ToLowerInvariant() : EngineKind);
        /// <summary>The engine's kind ("video", "program"...), finer than <see cref="Kind"/>.</summary>
        public string EngineKind { get; }
        public IReadOnlyList<QualityOptionViewModel> Options { get; }

        /// <summary>The subtitle languages the video has (empty for most files).</summary>
        public IReadOnlyList<Models.ScanSubtitle> Subtitles { get; init; } = Array.Empty<Models.ScanSubtitle>();

        [ObservableProperty]
        [NotifyPropertyChangedFor(nameof(Select))]
        private QualityOptionViewModel? _selected;

        /// <summary>True once this row's download was accepted by the server: the button turns green with a check mark.</summary>
        [ObservableProperty]
        private bool _isStarted;

        /// <summary>True while the start request is in flight.</summary>
        [ObservableProperty]
        private bool _isStarting;

        // Picking another quality makes the row downloadable again (the new pick has not been started).
        partial void OnSelectedChanged(QualityOptionViewModel? value) => IsStarted = false;

        /// <summary>The value for the API's "select" field. A video-only row is fine: the server adds the audio.</summary>
        public string? Select => Selected?.N.ToString(CultureInfo.InvariantCulture);

        public string Subtitle => $"{Group} · {Options.Count} option{(Options.Count == 1 ? "" : "s")}";

        // One flag per kind, used by the view to pick the icon and its colors.
        public bool IsVideo => Kind == FileKind.Video;
        public bool IsAudio => Kind == FileKind.Audio;
        public bool IsImage => Kind == FileKind.Image;
        public bool IsDocument => Kind == FileKind.Document;
        public bool IsArchive => Kind == FileKind.Archive;

        [RelayCommand]
        private void Download() => _download(this);   // generates DownloadCommand

        /// <summary>The engine's kind in words ("program" → "Program"). A program or an unknown
        /// file is said as it is, not lumped in with documents.</summary>
        public static string GroupOf(string engineKind, FileKind kind) => engineKind switch
        {
            "video" => "Video",
            "audio" => "Audio",
            "image" => "Image",
            "document" => "Document",
            "archive" => "Compressed",
            "program" => "Program",
            "" => kind switch
            {
                FileKind.Video => "Video",
                FileKind.Audio => "Audio",
                FileKind.Image => "Image",
                FileKind.Archive => "Compressed",
                _ => "Document",
            },
            _ => "Other file",
        };

        /// <summary>A group's name for a filter button: "Video", "Images", "Other files".</summary>
        public static string Plural(string group) => group switch
        {
            "Video" or "Audio" => group,
            "Compressed" => "Compressed",
            _ => group + "s",
        };
    }

    /// <summary>A type filter above the list: "All (12)", "Video (3)"...</summary>
    public sealed partial class FileFilterViewModel : ObservableObject
    {
        public FileFilterViewModel(string group, string label, ICommand pick)
        {
            Group = group;
            Label = label;
            Pick = pick;
        }

        /// <summary>The group shown ("" for all).</summary>
        public string Group { get; }
        public string Label { get; }
        public ICommand Pick { get; }

        [ObservableProperty]
        private bool _isActive;
    }

    public sealed partial class DownloadFilesViewModel : ObservableObject
    {
        private readonly Func<string, CancellationToken, Task<ScanResponse>> _scan;
        private readonly Func<string, string, string, bool, Task<DownloadJobInfo>> _start;
        private CancellationTokenSource? _cts;
        private string _scanId = "";
        private string _lastUrl = "";   // the link box's previous text, to tell typing from pasting
        private bool _quiet;            // true while the code (not the user) sets PageUrl

        /// <param name="scan">Scans a link, e.g. <c>(url, ct) =&gt; api.ScanAsync(url, ct)</c>.</param>
        /// <param name="start">Starts one download (scanId, select, folder, later) and returns the job. This is
        /// also the place to add the job to your downloads list (<c>downloads.Track(job)</c>).</param>
        public DownloadFilesViewModel(Func<string, CancellationToken, Task<ScanResponse>> scan, Func<string, string, string, bool, Task<DownloadJobInfo>> start)
        {
            _scan = scan;
            _start = start;
        }

        /// <summary>Set by the host: opens New download for one file; true when it was started or added.
        /// Without it a row's button starts the download straight away.</summary>
        public Func<NewDownloadArgs, Task<bool>>? OpenNewDownload { get; set; }

        /// <summary>Set when a scan found just one file: the list closed so New download can open for it.</summary>
        public NewDownloadArgs? SingleFile { get; private set; }

        /// <summary>Design-time sample (what the previewer shows).</summary>
        public DownloadFilesViewModel() : this(
            (_, _) => Task.FromException<ScanResponse>(new InvalidOperationException("design time")),
            (_, _, _, _) => Task.FromResult(new DownloadJobInfo()))
        {
            SetUrlQuietly("https://example.com/events/keynote-2026");
            void Add(string name, FileKind kind, params string[] opts)
            {
                var o = opts.Select((t, i) => new QualityOptionViewModel(i + 1, t, false)).ToList();
                Files.Add(new FileRowViewModel(name, kind, o, o[0], _ => { }) { Changed = Recount });
            }
            Add("keynote-2026-opening", FileKind.Video, "1080p · MP4 · 412 MB", "720p · MP4 · 220 MB", "480p · MP4 · 120 MB", "360p · MP4 · 70 MB");
            Add("keynote-2026-soundtrack", FileKind.Audio, "320 kbps · MP3 · 28 MB", "192 kbps · MP3 · 17 MB", "128 kbps · M4A · 11 MB");
            Add("event-poster", FileKind.Image, "4K · PNG · 9 MB", "1080p · JPG · 2 MB", "720p · JPG · 1 MB");
            Add("press-kit", FileKind.Document, "Original · PDF · 18 MB", "Compressed · PDF · 6 MB");
            Add("assets-bundle", FileKind.Archive, "Full · ZIP · 740 MB", "Lite · ZIP · 210 MB");
            NotifyFilesChanged();
        }

        public ObservableCollection<FileRowViewModel> Files { get; } = new();

        /// <summary>The type filters: "All" and one per type found, when there are two types or more.</summary>
        public ObservableCollection<FileFilterViewModel> Filters { get; } = new();
        public bool HasFilters => Filters.Count > 0;

        private string _filter = "";   // the group shown; "" = all

        private IEnumerable<FileRowViewModel> ShownRows => Files.Where(f => f.IsShown);

        /// <summary>The rows "Download selected" would start: ticked, shown, not started yet.</summary>
        private List<FileRowViewModel> SelectedRows => ShownRows.Where(f => f.IsChecked && !f.IsStarted).ToList();

        public int SelectedCount => SelectedRows.Count;
        public string DownloadSelectedText => SelectedCount == 0 ? "Download selected" : $"Download selected ({SelectedCount})";

        /// <summary>Ticks every row shown.</summary>
        [RelayCommand]
        private void SelectAll()
        {
            foreach (var f in ShownRows) f.IsChecked = true;
        }

        [RelayCommand]
        private void SelectNone()
        {
            foreach (var f in ShownRows) f.IsChecked = false;
        }

        [RelayCommand]
        private void PickFilter(string? group)
        {
            _filter = group ?? "";
            foreach (var f in Files) f.IsShown = _filter == "" || f.Group == _filter;
            foreach (var x in Filters) x.IsActive = x.Group == _filter;
            Recount();
        }

        private void Recount()
        {
            OnPropertyChanged(nameof(SelectedCount));
            OnPropertyChanged(nameof(DownloadSelectedText));
            DownloadSelectedCommand.NotifyCanExecuteChanged();
            DownloadSelectedLaterCommand.NotifyCanExecuteChanged();
        }

        private void BuildFilters()
        {
            Filters.Clear();
            var groups = Files.GroupBy(f => f.Group).ToList();
            if (groups.Count > 1)
            {
                Filters.Add(new FileFilterViewModel("", $"All ({Files.Count})", PickFilterCommand));
                foreach (var g in groups)
                    Filters.Add(new FileFilterViewModel(g.Key, $"{FileRowViewModel.Plural(g.Key)} ({g.Count()})", PickFilterCommand));
            }
            if (Filters.All(x => x.Group != _filter)) _filter = "";
            OnPropertyChanged(nameof(HasFilters));
            PickFilter(_filter);
        }

        /// <summary>The link box. Pasting a link scans it right away; typing waits for Enter.</summary>
        [ObservableProperty]
        private string _pageUrl = "";

        [ObservableProperty]
        [NotifyPropertyChangedFor(nameof(StatusText))]
        [NotifyCanExecuteChangedFor(nameof(DownloadSelectedCommand))]
        [NotifyCanExecuteChangedFor(nameof(DownloadSelectedLaterCommand))]
        private bool _isScanning;

        [ObservableProperty]
        [NotifyPropertyChangedFor(nameof(HasError))]
        private string? _error;

        [ObservableProperty]
        [NotifyPropertyChangedFor(nameof(StatusText))]
        private string? _notice;

        public bool HasError => !string.IsNullOrEmpty(Error);
        public bool HasFiles => Files.Count > 0;

        /// <summary>The hint line under the link box; it changes with the dialog's state.</summary>
        public string StatusText =>
            IsScanning ? "Scanning… this can take a few seconds"
            : Notice != null ? Notice
            : Files.Count == 0 ? "Paste a link and press Enter to find the files on that page"
            : $"{Files.Count} file{(Files.Count == 1 ? "" : "s")} found · tick the ones you want and pick a quality for each, or use a file's download icon";

        public event Action? Closed;

        // ---------- where files go ----------

        /// <summary>The folder downloads started here are saved in (the setting from the settings window).</summary>
        [ObservableProperty]
        public partial string SaveFolder { get; set; } = Fetchly.Settings.AppSettings.LoadDownloadFolder();

        /// <summary>Set by the window: shows a folder picker starting at the given folder; null when cancelled.</summary>
        public Func<string, Task<string?>>? PickFolder { get; set; }

        /// <summary>Changes the download folder (for this and later downloads).</summary>
        [RelayCommand]
        private async Task ChangeSaveFolder()
        {
            if (PickFolder == null) return;
            var dir = await PickFolder(SaveFolder);
            if (dir == null || !System.IO.Path.IsPathFullyQualified(dir)) return;
            Fetchly.Settings.AppSettings.SaveDownloadFolder(dir);
            SaveFolder = dir;
        }

        // Called by the toolkit whenever PageUrl changes.
        partial void OnPageUrlChanged(string value)
        {
            var old = _lastUrl;
            _lastUrl = value;
            Error = null;
            if (_quiet) return;
            // Typing edits one character at a time; anything bigger is a paste (or a drop).
            if (!IsTyping(old, value) && LooksLikeUrl(value.Trim())) _ = ScanAsync();
        }

        private void SetUrlQuietly(string url)
        {
            _quiet = true;
            PageUrl = url;
            _quiet = false;
        }

        /// <summary>Sets the link and scans it (use when the dialog is opened with a link already known).</summary>
        public Task OpenWithAsync(string url)
        {
            SetUrlQuietly(url);
            return ScanAsync();
        }

        /// <summary>Scans <see cref="PageUrl"/>. A newer scan replaces one still running.
        /// The toolkit generates <c>ScanCommand</c> from this (bound to Enter in the link box).</summary>
        [RelayCommand(AllowConcurrentExecutions = true)]
        public async Task ScanAsync()
        {
            var url = PageUrl.Trim();
            if (!LooksLikeUrl(url))
            {
                Error = "Enter a full link that starts with http:// or https://";
                return;
            }

            _cts?.Cancel();
            var cts = _cts = new CancellationTokenSource();
            Error = null;
            Notice = null;
            Files.Clear();
            _scanId = "";
            NotifyFilesChanged();
            IsScanning = true;
            try
            {
                var scan = await _scan(url, cts.Token);
                if (cts.IsCancellationRequested) return;
                Apply(scan);
                if (Files.Count == 0)
                {
                    var why = scan.Warnings is { Count: > 0 } w ? " " + w[0] : "";
                    Error = "No media was found on that page." + why;
                }
                else if (OpenNewDownload != null && OneFile() is { } single)
                {
                    // One file: no list to choose from, go straight to New download (as XDM does).
                    SingleFile = single;
                    Closed?.Invoke();
                }
            }
            catch (OperationCanceledException)
            {
                // replaced by a newer scan, or the dialog closed
            }
            catch (Exception ex)
            {
                if (!cts.IsCancellationRequested) Error = Fetchly.Service.ApiService.Describe(ex);
            }
            finally
            {
                if (ReferenceEquals(_cts, cts))
                {
                    _cts = null;
                    IsScanning = false;
                }
            }
        }

        /// <summary>Cancels a scan in progress (called when the dialog closes).</summary>
        public void CancelScan() => _cts?.Cancel();

        private bool CanStartDownloads() => SelectedCount > 0 && !IsScanning;

        // Only what is ticked and shown: a filter on "Video" starts the ticked videos alone.
        [RelayCommand(CanExecute = nameof(CanStartDownloads))]
        private Task DownloadSelectedAsync() => StartRowsAsync(SelectedRows, later: false, "File list: Download selected");      // DownloadSelectedCommand

        [RelayCommand(CanExecute = nameof(CanStartDownloads))]
        private Task DownloadSelectedLaterAsync() => StartRowsAsync(SelectedRows, later: true, "File list: Download selected later"); // DownloadSelectedLaterCommand

        [RelayCommand]
        private void Close() => Closed?.Invoke();                                 // generates CloseCommand

        /// <summary>Fills the rows from a scan: each item becomes a row, its variants the picker
        /// options, and the rows listed in <c>default_quality</c> are preselected.</summary>
        private void Apply(ScanResponse scan)
        {
            _scanId = scan.ScanId;
            var defaults = (scan.DefaultQuality ?? new List<ScanItem>())
                .SelectMany(i => i.Variants ?? new List<ScanVariant>())
                .Select(v => v.N)
                .ToHashSet();

            Files.Clear();
            foreach (var item in scan.Items ?? new List<ScanItem>())
            {
                if (item.Variants is not { Count: > 0 } variants) continue;
                var options = variants.Select(v => new QualityOptionViewModel(v.N, Describe(v), v.VideoOnly, v.Format)).ToList();
                var selected = options.FirstOrDefault(o => defaults.Contains(o.N)) ?? options[0];
                // A direct file has no title, and "source" names the detector ("direct"), not the file:
                // fall back to the file name in the link, as the download list will show it.
                var name = !string.IsNullOrWhiteSpace(item.Title) ? item.Title!
                         : FileNameFromUrl(item.Source) ?? FileNameFromUrl(scan.Url)
                           ?? (!string.IsNullOrWhiteSpace(item.Source) ? item.Source! : "Untitled");
                Files.Add(new FileRowViewModel(name, KindOf(item.Kind), options, selected, DownloadOne, item.Kind ?? "")
                {
                    Subtitles = item.Subtitles ?? new List<ScanSubtitle>(),
                    Changed = Recount,
                });
            }
            NotifyFilesChanged();
        }

        /// <summary>"https://x.com/a/My%20Video.mp4?sig=1" → "My Video.mp4"; null when the link has no file name.</summary>
        private static string? FileNameFromUrl(string? url)
        {
            if (!Uri.TryCreate(url, UriKind.Absolute, out var u) || (u.Scheme != Uri.UriSchemeHttp && u.Scheme != Uri.UriSchemeHttps))
                return null;
            var last = Uri.UnescapeDataString(u.Segments.LastOrDefault() ?? "").Trim('/');
            return last.Contains('.') ? last : null;
        }

        private void NotifyFilesChanged()
        {
            OnPropertyChanged(nameof(HasFiles));
            OnPropertyChanged(nameof(StatusText));
            BuildFilters();
        }

        /// <summary>New download's arguments when the scan found one file. A video page (YouTube, say) lists
        /// the video and its sound track as two items with the same title: that is one file too, and
        /// the sound's options join the Quality list as "Audio only · …". Null when there are several.</summary>
        private NewDownloadArgs? OneFile()
        {
            if (Files.Count == 1) return ArgsFor(Files[0]);
            if (Files.Count != 2) return null;
            var video = Files.FirstOrDefault(f => f.Kind == FileKind.Video);
            var audio = Files.FirstOrDefault(f => f.Kind == FileKind.Audio);
            if (video == null || audio == null || !string.Equals(video.Name, audio.Name, StringComparison.Ordinal)) return null;
            var options = video.Options
                .Concat(audio.Options.Select(o => new QualityOptionViewModel(o.N, "Audio only · " + o.Display, false, o.Format)))
                .ToList();
            return new NewDownloadArgs(_scanId, PageUrl.Trim(), video.Name, FileKind.Video, options,
                options.FirstOrDefault(o => o.N == video.Selected?.N), video.Subtitles);
        }

        private NewDownloadArgs ArgsFor(FileRowViewModel row) =>
            new(_scanId, PageUrl.Trim(), row.Name, row.Kind, row.Options, row.Selected, row.Subtitles);

        /// <summary>A row's button: New download for that file (or a straight start without a host for it).</summary>
        private void DownloadOne(FileRowViewModel row)
        {
            if (OpenNewDownload == null) { _ = StartRowsAsync(new[] { row }, later: false, "File list: a row's download button"); return; }
            _ = OpenOneAsync(row);
        }

        private async Task OpenOneAsync(FileRowViewModel row)
        {
            if (row.IsStarting || OpenNewDownload == null) return;
            row.IsStarting = true;
            try
            {
                if (await OpenNewDownload(ArgsFor(row))) row.IsStarted = true;
            }
            catch (Exception ex) { Error = Fetchly.Service.ApiService.Describe(ex); }
            finally { row.IsStarting = false; }
        }

        /// <summary>Starts the given rows one after another, each in its category's folder. A row turns
        /// green when the server accepts it; rows that were already started are skipped, so nothing is
        /// downloaded twice. later = add them paused.</summary>
        private async Task StartRowsAsync(IReadOnlyList<FileRowViewModel> rows, bool later, string action)
        {
            using var because = Fetchly.Service.ApiService.Because($"{action} ({rows.Count} file(s))");
            Error = null;
            var started = 0;
            string? firstError = null;
            var categories = Categories.Load();
            foreach (var row in rows)
            {
                if (row.IsStarted || row.IsStarting || row.Select is not { } select) continue;
                row.IsStarting = true;
                try
                {
                    var folder = Categories.ForFile(categories, row.EngineKind, row.Selected?.Format).FolderPath;
                    await _start(_scanId, select, folder, later);
                    row.IsStarted = true;
                    started++;
                }
                catch (Exception ex)
                {
                    firstError ??= Fetchly.Service.ApiService.Describe(ex);
                }
                finally
                {
                    row.IsStarting = false;
                }
            }
            if (firstError != null) Error = started > 0 ? $"{started} started, then: {firstError}" : firstError;
            else if (started > 0)
                Notice = later ? (started == 1 ? "Added to the list, not started" : $"{started} downloads added, not started")
                       : started == 1 ? "Download started" : $"{started} downloads started";
        }

        /// <summary>True when <paramref name="b"/> differs from <paramref name="a"/> by at most one
        /// character inserted, deleted or replaced, i.e. what a single key press does.</summary>
        private static bool IsTyping(string a, string b)
        {
            if (Math.Abs(a.Length - b.Length) > 1) return false;
            int p = 0;
            while (p < a.Length && p < b.Length && a[p] == b[p]) p++;
            int s = 0;
            while (s < a.Length - p && s < b.Length - p && a[a.Length - 1 - s] == b[b.Length - 1 - s]) s++;
            return a.Length - p - s <= 1 && b.Length - p - s <= 1;
        }

        private static bool LooksLikeUrl(string s) =>
            Uri.TryCreate(s, UriKind.Absolute, out var u) && (u.Scheme == Uri.UriSchemeHttp || u.Scheme == Uri.UriSchemeHttps);

        private static FileKind KindOf(string? kind) => kind switch
        {
            "video" => FileKind.Video,
            "audio" => FileKind.Audio,
            "image" => FileKind.Image,
            "archive" => FileKind.Archive,
            _ => FileKind.Document,
        };

        /// <summary>"720p · MP4 · 13 MB": label, format and size, skipping what is unknown.</summary>
        private static string Describe(ScanVariant v)
        {
            var parts = new List<string>();
            if (!string.IsNullOrWhiteSpace(v.Label)) parts.Add(v.Label);
            if (!string.IsNullOrWhiteSpace(v.Format)) parts.Add(v.Format!.ToUpperInvariant());
            var size = FormatSize(v.Size);
            if (size.Length > 0) parts.Add(size);
            return string.Join(" · ", parts);
        }

        private static string FormatSize(long bytes)
        {
            if (bytes <= 0) return "";
            var inv = CultureInfo.InvariantCulture;
            double mb = bytes / 1048576.0;
            if (mb >= 1024) return (mb / 1024).ToString("0.#", inv) + " GB";
            if (mb >= 1) return mb.ToString("0", inv) + " MB";
            return (bytes / 1024.0).ToString("0", inv) + " KB";
        }
    }
}
