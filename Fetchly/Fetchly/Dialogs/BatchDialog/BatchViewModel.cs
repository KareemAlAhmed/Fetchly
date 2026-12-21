using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Services;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.BatchDialog
{
    /// <summary>One link of a batch that could not be added, and why.</summary>
    public sealed record BatchFailure(string Url, string Why);

    /// <summary>
    /// Batch download, like XDM's: a numbered address ("img_*.jpg" from 1 to 40) or a pasted list
    /// of links. Each link is scanned and its best file added, in its category's folder, started
    /// at once or kept for later (the schedule).
    /// </summary>
    public sealed partial class BatchViewModel : ObservableObject
    {
        /// <summary>Scans one link and adds its best file; later = "Download later". Throws with the reason.</summary>
        private readonly Func<string, bool, CancellationToken, Task> _add;
        private CancellationTokenSource? _cts;

        public BatchViewModel(Func<string, bool, CancellationToken, Task> add, string? pasted = null)
        {
            _add = add;
            if (!string.IsNullOrWhiteSpace(pasted))
            {
                IsList = true;
                ListText = pasted.Trim();
            }
            Update();
        }

        /// <summary>Design-time sample.</summary>
        public BatchViewModel() : this((_, _, _) => Task.CompletedTask)
        {
            Pattern = "https://example.com/photos/img_*.jpg";
        }

        /// <summary>Raised when the window should close.</summary>
        public event Action? Closed;

        // ---------- the links ----------

        [ObservableProperty, NotifyPropertyChangedFor(nameof(IsNumbered), nameof(ListMode), nameof(NumberedMode))]
        public partial bool IsList { get; set; }
        public bool IsNumbered => !IsList;

        // The mode buttons: clicking the chosen one again keeps it chosen.
        public bool NumberedMode { get => !IsList; set { if (value) IsList = false; OnPropertyChanged(); } }
        public bool ListMode { get => IsList; set { if (value) IsList = true; OnPropertyChanged(); } }

        [ObservableProperty] public partial string Pattern { get; set; } = "";
        [ObservableProperty] public partial string From { get; set; } = "1";
        [ObservableProperty] public partial string To { get; set; } = "10";

        public IReadOnlyList<string> DigitOptions { get; } = new[] { "As typed", "2 digits (01)", "3 digits (001)", "4 digits (0001)" };
        [ObservableProperty] public partial string Digits { get; set; } = "As typed";

        [ObservableProperty] public partial string ListText { get; set; } = "";

        partial void OnIsListChanged(bool value) => Update();
        partial void OnPatternChanged(string value) => Update();
        partial void OnFromChanged(string value) => Update();
        partial void OnToChanged(string value) => Update();
        partial void OnDigitsChanged(string value) => Update();
        partial void OnListTextChanged(string value) => Update();

        private List<string> _links = new();

        /// <summary>"12 links: …/img_01.jpg … …/img_12.jpg", or what is wrong.</summary>
        [ObservableProperty] public partial string Preview { get; set; } = "";
        [ObservableProperty] public partial bool PreviewIsError { get; set; }

        private void Update()
        {
            var (links, error) = IsList
                ? BatchLinks.FromText(ListText)
                : BatchLinks.Expand(Pattern, From, To, DigitOptions.ToList().IndexOf(Digits) is var i and > 0 ? i + 1 : 0);
            _links = links;
            PreviewIsError = error != null && links.Count == 0;
            Preview = links.Count switch
            {
                _ when PreviewIsError => error!,
                0 => IsList ? "Paste the links, one per line." : "Type the address with a * where the number goes.",
                1 => "1 link: " + links[0],
                _ => $"{links.Count} links: {links[0]}  …  {links[^1]}" + (error != null ? "  (" + error + ")" : ""),
            };
            StartCommand.NotifyCanExecuteChanged();
            StartLaterCommand.NotifyCanExecuteChanged();
        }

        // ---------- adding them ----------

        [ObservableProperty, NotifyPropertyChangedFor(nameof(IsIdle)), NotifyCanExecuteChangedFor(nameof(StartCommand), nameof(StartLaterCommand))]
        public partial bool IsRunning { get; set; }
        public bool IsIdle => !IsRunning;

        [ObservableProperty] public partial double Percent { get; set; }
        [ObservableProperty] public partial string Status { get; set; } = "";
        public ObservableCollection<BatchFailure> Failures { get; } = new();
        [ObservableProperty] public partial bool HasFailures { get; set; }

        private bool CanStart() => !IsRunning && _links.Count > 0;

        [RelayCommand(CanExecute = nameof(CanStart))] private Task Start() => Run(later: false);
        [RelayCommand(CanExecute = nameof(CanStart))] private Task StartLater() => Run(later: true);

        /// <summary>Adds every link, three at a time (each is a scan, which mostly waits on the site).</summary>
        private async Task Run(bool later)
        {
            var links = _links.ToList();
            IsRunning = true;
            Failures.Clear();
            HasFailures = false;
            _cts = new CancellationTokenSource();
            var ct = _cts.Token;
            int done = 0, added = 0;
            void Report() => Status = $"Adding {done} of {links.Count}…" + (Failures.Count > 0 ? $" · {Failures.Count} could not be added" : "");
            Report();

            using var because = Fetchly.Service.ApiService.Because($"Batch: {(later ? "Download later" : "Download all")} ({links.Count} link(s))");
            using var gate = new SemaphoreSlim(3);
            var tasks = links.Select(async url =>
            {
                await gate.WaitAsync(ct).ConfigureAwait(true);
                try
                {
                    await _add(url, later, ct).ConfigureAwait(true);
                    added++;
                }
                catch (OperationCanceledException) when (ct.IsCancellationRequested) { }
                catch (Exception ex)
                {
                    Failures.Add(new BatchFailure(url, ex.Message));
                    HasFailures = true;
                }
                finally
                {
                    gate.Release();
                    done++;
                    Percent = 100.0 * done / links.Count;
                    if (!ct.IsCancellationRequested) Report();
                }
            }).ToList();
            try { await Task.WhenAll(tasks); }
            catch (OperationCanceledException) { }

            IsRunning = false;
            var where = later ? " to the list, waiting for you or the schedule" : "";
            if (ct.IsCancellationRequested) Status = $"Stopped: {added} of {links.Count} added{where}.";
            else if (Failures.Count == 0) { Closed?.Invoke(); return; }   // all added: nothing more to show
            else Status = $"{added} of {links.Count} added{where}. These could not be:";
        }

        [RelayCommand]
        private void Cancel()
        {
            if (IsRunning) _cts?.Cancel();
            else Closed?.Invoke();
        }
    }
}
