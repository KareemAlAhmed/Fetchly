using Avalonia.Controls;
using Avalonia.Platform.Storage;
using System;
using System.IO;
using System.Threading.Tasks;

namespace Fetchly.Dialogs
{
    /// <summary>The system folder picker, opened at a given folder.</summary>
    public static class FolderPicker
    {
        /// <summary>Returns the chosen folder's local path, or null when cancelled.</summary>
        public static async Task<string?> PickAsync(TopLevel owner, string start, string title = "Save downloads in")
        {
            var options = new FolderPickerOpenOptions { Title = title, AllowMultiple = false };
            try
            {
                if (Directory.Exists(start))
                    options.SuggestedStartLocation = await owner.StorageProvider.TryGetFolderFromPathAsync(start);
            }
            catch (Exception) { /* open at the picker's own default */ }
            var picked = await owner.StorageProvider.OpenFolderPickerAsync(options);
            return picked.Count > 0 ? picked[0].TryGetLocalPath() : null;
        }
    }
}
