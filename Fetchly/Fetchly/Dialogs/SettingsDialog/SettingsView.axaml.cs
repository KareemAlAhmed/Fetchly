using Avalonia;
using Avalonia.Controls;
using Avalonia.Platform.Storage;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.Input.Platform;
using Avalonia.VisualTree;
using System;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.SettingsDialog
{
    public partial class SettingsView : Window
    {
        private SettingsViewModel? _vm;
        private readonly Action _onVmClosed;

        public SettingsView()
        {
            _onVmClosed = () => Close();
            InitializeComponent();
        }

        /// <summary>Opens the settings over <paramref name="owner"/>; completes when they close.</summary>
        public static Task ShowAsync(Window owner, SettingsViewModel vm)
            => new SettingsView { DataContext = vm }.ShowDialog(owner);

        protected override void OnDataContextChanged(EventArgs e)
        {
            base.OnDataContextChanged(e);
            if (_vm != null)
            {
                _vm.Closed -= _onVmClosed;
                _vm.PickFolder = null;
                _vm.PickProgram = null;
            }
            _vm = DataContext as SettingsViewModel;
            if (_vm != null)
            {
                _vm.Closed += _onVmClosed;
                _vm.PickFolder = start => FolderPicker.PickAsync(this, start);
                _vm.PickProgram = PickProgramAsync;
                _vm.CopyText = async text => { if (Clipboard is { } c) await c.SetTextAsync(text); };
            }
        }

        protected override void OnOpened(EventArgs e)
        {
            base.OnOpened(e);
            _vm?.WatchBridge(true);
        }

        /// <summary>The system file picker, for the virus scanner program.</summary>
        private async System.Threading.Tasks.Task<string?> PickProgramAsync()
        {
            var picked = await StorageProvider.OpenFilePickerAsync(new Avalonia.Platform.Storage.FilePickerOpenOptions
            {
                Title = "Choose the virus scanner program",
                AllowMultiple = false,
                FileTypeFilter = new[] { new Avalonia.Platform.Storage.FilePickerFileType("Programs") { Patterns = new[] { "*.exe", "*.cmd", "*.bat" } } },
            });
            return picked.Count > 0 ? picked[0].TryGetLocalPath() : null;
        }

        protected override void OnClosed(EventArgs e)
        {
            if (_vm != null)
            {
                _vm.Closed -= _onVmClosed;
                _vm.PickFolder = null;
                _vm.CopyText = null;
                _vm.WatchBridge(false);
            }
            base.OnClosed(e);
        }

        protected override void OnKeyDown(KeyEventArgs e)
        {
            base.OnKeyDown(e);
            if (e.Key == Key.Escape) { Close(); e.Handled = true; }
        }

        // No title bar: drag the window by empty card space.
        private void OnCardPressed(object? sender, PointerPressedEventArgs e)
        {
            if (!e.GetCurrentPoint(this).Properties.IsLeftButtonPressed) return;
            for (var v = e.Source as Visual; v != null && !ReferenceEquals(v, sender); v = v.GetVisualParent())
                if (v is TemplatedControl) return;
            BeginMoveDrag(e);
        }
    }
}
