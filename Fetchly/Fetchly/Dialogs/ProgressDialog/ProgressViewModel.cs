using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Models;
using Fetchly.ViewModels;
using System;
using System.ComponentModel;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.ProgressDialog
{
    /// <summary>What the progress window can ask the app to do with its download.</summary>
    public sealed record ProgressActions(
        Func<JobRowViewModel, Task> Pause,
        Func<JobRowViewModel, Task> Resume,
        Func<JobRowViewModel, Task> Cancel,
        Action<JobRowViewModel> ShowInFolder);

    /// <summary>
    /// One download's own window, modelled on XDM's: the name, a big percentage and bar, how much is
    /// downloaded, the speed and time left, and what is happening now. It follows the download's row,
    /// so it updates with every progress event. Closing it ("Hide") leaves the download running.
    /// </summary>
    public sealed partial class ProgressViewModel : ObservableObject
    {
        private readonly ProgressActions _actions;

        public ProgressViewModel(JobRowViewModel row, ProgressActions actions)
        {
            Row = row;
            _actions = actions;
            row.PropertyChanged += OnRowChanged;
        }

        /// <summary>Design-time sample.</summary>
        public ProgressViewModel() : this(
            new JobRowViewModel(new DownloadJobInfo { Id = "x", FileName = "Stock Videos & Full HD Video Clips.mp4", Kind = "video", State = "running" }, 1),
            new ProgressActions(_ => Task.CompletedTask, _ => Task.CompletedTask, _ => Task.CompletedTask, _ => { }))
        { }

        public JobRowViewModel Row { get; }

        /// <summary>"42% Stock Videos….mp4", the window's title, as in XDM.</summary>
        public string Title => Row.IsCompleted ? Row.Name : $"{Row.PercentText} {Row.Name}";

        /// <summary>"Downloaded 12.4 MB of 60.6 MB".</summary>
        public string DownloadedText => "Downloaded " + Row.BytesText;

        /// <summary>What is happening now: the engine's notice, the error, or the state.</summary>
        public string StatusText => Row.State switch
        {
            "running" when !string.IsNullOrEmpty(Row.Job.Notice) => Row.Job.Notice!,
            "running" when Row.Job.Parts > 1 => $"Downloading · step {Math.Max(Row.Job.Part, 1)} of {Row.Job.Parts}",
            "running" => "Downloading",
            "failed" => Row.ErrorText,
            _ => Row.StateLabel,
        };

        private void OnRowChanged(object? sender, PropertyChangedEventArgs e)
        {
            switch (e.PropertyName)
            {
                case nameof(JobRowViewModel.PercentText):
                case nameof(JobRowViewModel.Name):
                    OnPropertyChanged(nameof(Title));
                    break;
                case nameof(JobRowViewModel.BytesText):
                    OnPropertyChanged(nameof(DownloadedText));
                    break;
                case nameof(JobRowViewModel.State):
                    OnPropertyChanged(nameof(Title));
                    OnPropertyChanged(nameof(StatusText));
                    break;
                case nameof(JobRowViewModel.SubText):
                case nameof(JobRowViewModel.ErrorText):
                    OnPropertyChanged(nameof(StatusText));
                    break;
            }
        }

        [ObservableProperty] public partial string? Error { get; set; }

        [RelayCommand]
        private Task Pause() => Run(_actions.Pause);

        [RelayCommand]
        private Task Resume() => Run(_actions.Resume);

        [RelayCommand]
        private Task Cancel() => Run(_actions.Cancel);

        [RelayCommand]
        private void ShowInFolder() => _actions.ShowInFolder(Row);

        private async Task Run(Func<JobRowViewModel, Task> action)
        {
            Error = null;
            try { await action(Row); }
            catch (Exception ex) { Error = Fetchly.Service.ApiService.Describe(ex); }
        }

        /// <summary>The window should close (Hide, or the download is over).</summary>
        public event Action? Closed;

        [RelayCommand]
        public void Hide() => Closed?.Invoke();

        /// <summary>Stops following the row (the window closed).</summary>
        public void Detach() => Row.PropertyChanged -= OnRowChanged;
    }
}
