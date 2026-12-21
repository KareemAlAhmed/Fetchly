using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Models;
using Fetchly.Settings;
using Fetchly.ViewModels;
using System;
using System.IO;

namespace Fetchly.Dialogs.CompleteDialog
{
    /// <summary>
    /// "Download complete", modelled on XDM's: the file, where it is, and Open / Open folder / Close,
    /// with "Don't show this again" (Settings turns it back on).
    /// </summary>
    public sealed partial class CompleteViewModel : ObservableObject
    {
        private readonly Action<JobRowViewModel> _open;
        private readonly Action<JobRowViewModel> _showInFolder;

        public CompleteViewModel(JobRowViewModel row, Action<JobRowViewModel> open, Action<JobRowViewModel> showInFolder)
        {
            Row = row;
            _open = open;
            _showInFolder = showInFolder;
        }

        /// <summary>Design-time sample.</summary>
        public CompleteViewModel() : this(
            new JobRowViewModel(new DownloadJobInfo { Id = "x", FileName = "Stock Videos & Full HD Video Clips.mp4", Kind = "video", State = "completed" }, 1),
            _ => { }, _ => { })
        { }

        public JobRowViewModel Row { get; }

        /// <summary>The folder the file is in.</summary>
        public string Folder => Row.Output is { Length: > 0 } f ? Path.GetDirectoryName(f) ?? Row.OutDir : Row.OutDir;

        [ObservableProperty] public partial bool DontShowAgain { get; set; }

        partial void OnDontShowAgainChanged(bool value) => AppSettings.SaveShowComplete(!value);

        public event Action? Closed;

        [RelayCommand]
        private void Open()
        {
            _open(Row);
            Closed?.Invoke();
        }

        [RelayCommand]
        private void OpenFolder()
        {
            _showInFolder(Row);
            Closed?.Invoke();
        }

        /// <summary>Opens the checksum window for the file, and closes this one.</summary>
        [RelayCommand]
        private void Checksum()
        {
            if (Row.Output is { Length: > 0 } path) Fetchly.ViewModels.MainViewModel.OpenChecksum(path);
            Closed?.Invoke();
        }

        [RelayCommand]
        private void Close() => Closed?.Invoke();
    }
}
