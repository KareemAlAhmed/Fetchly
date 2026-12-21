using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Services;
using Fetchly.ViewModels;
using System;
using System.Collections.ObjectModel;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.ChecksumDialog
{
    /// <summary>One line of the dialog: "SHA-256  e3b0c4…", marked when it is the one that matched.</summary>
    public partial class ChecksumRow : ObservableObject
    {
        private readonly Func<string, Task>? _copy;

        public ChecksumRow(string algorithm, Func<string, Task>? copy) { Algorithm = algorithm; _copy = copy; }

        public string Algorithm { get; }
        [ObservableProperty] public partial string Hex { get; set; } = "";
        [ObservableProperty] public partial bool IsMatch { get; set; }
        [ObservableProperty] public partial bool IsMismatch { get; set; }

        [RelayCommand]
        private async Task Copy() { if (_copy != null && Hex.Length > 0) await _copy(Hex); }
    }

    /// <summary>
    /// Checksums of a downloaded file, and a box for the one the download page gives:
    /// the dialog says whether they match, so a damaged or swapped file is noticed.
    /// </summary>
    public partial class ChecksumViewModel : ViewModelBase
    {
        private readonly string _path;
        private readonly CancellationTokenSource _cts = new();

        public ChecksumViewModel() : this(Path.Combine(Path.GetTempPath(), "example.iso")) { }   // designer

        public ChecksumViewModel(string path)
        {
            _path = path;
            FileName = Path.GetFileName(path);
            foreach (var a in Checksums.Algorithms) Rows.Add(new ChecksumRow(a, text => CopyText?.Invoke(text) ?? Task.CompletedTask));
        }

        public event Action? Closed;

        /// <summary>Set by the window: puts text on the clipboard.</summary>
        public Func<string, Task>? CopyText { get; set; }

        public string FileName { get; }
        public ObservableCollection<ChecksumRow> Rows { get; } = new();

        [ObservableProperty] public partial bool IsBusy { get; set; }
        [ObservableProperty] public partial double Percent { get; set; }
        [ObservableProperty] public partial string? Status { get; set; }
        [ObservableProperty] public partial bool IsError { get; set; }

        [ObservableProperty] public partial string Expected { get; set; } = "";
        [ObservableProperty] public partial string? Verdict { get; set; }
        [ObservableProperty] public partial bool IsMatch { get; set; }
        [ObservableProperty] public partial bool IsMismatch { get; set; }

        private bool _done;

        public async Task LoadAsync()
        {
            if (!File.Exists(_path))
            {
                Fail("The file is no longer where it was saved.");
                return;
            }
            var size = new FileInfo(_path).Length;
            IsBusy = true;
            Status = $"Reading the file ({Fetchly.Models.DownloadJobInfo.FormatSize(size)})…";
            var progress = new Progress<double>(f =>
            {
                Percent = f * 100;
                Status = $"Reading the file: {f * 100:0}% of {Fetchly.Models.DownloadJobInfo.FormatSize(size)}";
            });
            try
            {
                var sums = await Checksums.ComputeAsync(_path, progress, _cts.Token);
                foreach (var s in sums) Rows.First(r => r.Algorithm == s.Algorithm).Hex = s.Hex;
                _done = true;
                Status = null;
                Compare();
            }
            catch (OperationCanceledException) { }
            catch (Exception ex) { Fail("Could not read the file: " + ex.Message); }
            finally { IsBusy = false; }
        }

        private void Fail(string message) { Status = message; IsError = true; }

        /// <summary>Called with the clipboard's text when the window opens: if it is just a checksum
        /// (copied from the download page), it goes in the box.</summary>
        public void OfferClipboard(string? text)
        {
            if (Expected.Length > 0 || text is not { Length: > 0 and < 300 }) return;
            if (Checksums.ParseExpected(text).Hex != null) Expected = text.Trim();
        }

        partial void OnExpectedChanged(string value) => Compare();

        private void Compare()
        {
            foreach (var r in Rows) { r.IsMatch = false; r.IsMismatch = false; }
            IsMatch = IsMismatch = false;
            var (hex, problem) = Checksums.ParseExpected(Expected);
            if (hex == null) { Verdict = problem; return; }
            var kind = Checksums.KindOf(hex)!;
            if (!_done) { Verdict = $"That is a {kind} checksum. It is compared as soon as the file has been read."; return; }
            var row = Rows.First(r => r.Algorithm == kind);
            if (row.Hex == hex)
            {
                row.IsMatch = IsMatch = true;
                Verdict = $"It matches. The file's {kind} is the same as the page's: the file is complete and unchanged.";
            }
            else
            {
                row.IsMismatch = IsMismatch = true;
                Verdict = $"It does not match. The file's {kind} is different: the file is damaged or incomplete, or it is not the file the page means. Download it again, from the page that gave the checksum.";
            }
        }

        /// <summary>Stops reading the file (the window was closed).</summary>
        public void Stop() => _cts.Cancel();

        [RelayCommand]
        private void Close() { Stop(); Closed?.Invoke(); }
    }
}
