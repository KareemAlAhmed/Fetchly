using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.Markup.Xaml;
using Avalonia.VisualTree;
using System;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.DownloadFilesDialog
{
    public partial class DownloadFilesView : Window
    {
        private DownloadFilesViewModel? _vm;
        private readonly Action _onVmClosed;

        public DownloadFilesView()
        {
            _onVmClosed = () => Close();
            InitializeComponent();
            Fetchly.Behaviors.ClickGuard.Attach(this); // no presses meant for another app
        }

        /// <summary>Opens the dialog over <paramref name="owner"/> (alone when null); completes when it closes.</summary>
        public static Task ShowAsync(Window? owner, DownloadFilesViewModel vm, string? initialUrl = null)
        {
            var dialog = new DownloadFilesView { DataContext = vm };
            if (!string.IsNullOrWhiteSpace(initialUrl)) _ = vm.OpenWithAsync(initialUrl);
            return DialogHost.ShowAsync(dialog, owner);
        }

        protected override void OnOpened(EventArgs e)
        {
            base.OnOpened(e);
            UrlBox.Focus();      // ready to paste
            UrlBox.SelectAll();  // so a pasted link replaces any old one
        }

        protected override void OnDataContextChanged(EventArgs e)
        {
            base.OnDataContextChanged(e);
            if (_vm != null) { _vm.Closed -= _onVmClosed; _vm.PickFolder = null; }
            _vm = DataContext as DownloadFilesViewModel;
            if (_vm != null)
            {
                _vm.Closed += _onVmClosed;   // the Close button closes the window
                _vm.PickFolder = start => FolderPicker.PickAsync(this, start);
            }
        }

        protected override void OnClosed(EventArgs e)
        {
            if (_vm != null)
            {
                _vm.Closed -= _onVmClosed;
                _vm.PickFolder = null;
                _vm.CancelScan();   // do not leave a scan running for a dialog nobody sees
            }
            base.OnClosed(e);
        }

        // Esc closes the dialog, like the Close button.
        protected override void OnKeyDown(KeyEventArgs e)
        {
            base.OnKeyDown(e);
            if (e.Key == Key.Escape) { Close(); e.Handled = true; }
        }

        // No title bar, so let the user drag the window by the card.
        private void OnCardPressed(object? sender, PointerPressedEventArgs e)
        {
            if (!e.GetCurrentPoint(this).Properties.IsLeftButtonPressed) return;

            // Only drag from empty card space: if the press started on a real control
            // (ComboBox, TextBox, Button, the list's ScrollViewer), let that control handle it.
            for (var v = e.Source as Visual; v != null && !ReferenceEquals(v, sender); v = v.GetVisualParent())
                if (v is TemplatedControl) return;

            BeginMoveDrag(e);
        }
    }
}