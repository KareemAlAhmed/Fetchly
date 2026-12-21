using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using System;

namespace Fetchly.Dialogs.FileExistsDialog
{
    public sealed partial class FileExistsViewModel : ObservableObject
    {
        public FileExistsViewModel(string fileName, string folder)
        {
            FileName = fileName;
            Folder = folder;
        }

        /// <summary>Design-time sample.</summary>
        public FileExistsViewModel() : this("Some video [1080p].mp4", @"C:\Users\me\Downloads\Fetchly\Video") { }

        public string FileName { get; }
        public string Folder { get; }

        /// <summary>"rename", "overwrite" or null (cancel).</summary>
        public event Action<string?>? Chosen;

        [RelayCommand] private void Rename() => Chosen?.Invoke("rename");
        [RelayCommand] private void Overwrite() => Chosen?.Invoke("overwrite");
        [RelayCommand] private void Cancel() => Chosen?.Invoke(null);
    }
}
