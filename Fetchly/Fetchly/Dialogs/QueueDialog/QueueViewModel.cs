using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using System;
using System.Collections.Generic;
using System.Linq;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.QueueDialog
{
    /// <summary>A new queue, or a queue's name and limit. The main queue's limit is the overall
    /// "at a time" setting, so for it only the name is asked.</summary>
    public sealed partial class QueueViewModel : ObservableObject
    {
        private readonly Func<string, int, Task> _save;

        /// <param name="save">Saves (name, max); throws with the engine's words when refused.</param>
        public QueueViewModel(string title, string name, int max, bool askMax, string saveText, Func<string, int, Task> save)
        {
            Title = title;
            Name = name;
            AskMax = askMax;
            SaveText = saveText;
            _save = save;
            MaxOptions = Enumerable.Range(1, 16).ToArray();
            Max = Math.Clamp(max, 1, 16);
        }

        /// <summary>Design-time sample.</summary>
        public QueueViewModel() : this("New queue", "Music", 2, true, "Create", (_, _) => Task.CompletedTask) { }

        public string Title { get; }
        public bool AskMax { get; }
        public string SaveText { get; }
        public IReadOnlyList<int> MaxOptions { get; }

        [ObservableProperty, NotifyCanExecuteChangedFor(nameof(SaveCommand))]
        public partial string Name { get; set; } = "";

        partial void OnNameChanged(string value) => Error = null;

        [ObservableProperty] public partial int Max { get; set; }

        [ObservableProperty, NotifyPropertyChangedFor(nameof(HasError))]
        public partial string? Error { get; set; }
        public bool HasError => !string.IsNullOrEmpty(Error);

        [ObservableProperty, NotifyCanExecuteChangedFor(nameof(SaveCommand))]
        public partial bool IsSaving { get; set; }

        private bool CanSave() => !IsSaving && Name.Trim().Length > 0;

        [RelayCommand(CanExecute = nameof(CanSave))]
        private async Task Save()
        {
            IsSaving = true;
            try
            {
                await _save(Name.Trim(), Max);
                Closed?.Invoke(true);
            }
            catch (Exception ex) { Error = Fetchly.Service.ApiService.Describe(ex); }
            finally { IsSaving = false; }
        }

        [RelayCommand] private void Cancel() => Closed?.Invoke(false);

        /// <summary>True when saved.</summary>
        public event Action<bool>? Closed;
    }
}
