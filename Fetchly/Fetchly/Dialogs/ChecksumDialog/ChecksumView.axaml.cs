using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.Input.Platform;
using Avalonia.VisualTree;
using System;

namespace Fetchly.Dialogs.ChecksumDialog
{
    /// <summary>The checksum window. Not modal: downloads can be watched while a big file is read.</summary>
    public partial class ChecksumView : Window
    {
        private ChecksumViewModel? _vm;

        public ChecksumView()
        {
            InitializeComponent();
        }

        public ChecksumView(ChecksumViewModel vm) : this()
        {
            _vm = vm;
            DataContext = vm;
            vm.Closed += Close;
            vm.CopyText = async text => { if (Clipboard is { } c) await c.SetTextAsync(text); };
        }

        protected override async void OnOpened(EventArgs e)
        {
            base.OnOpened(e);
            // A checksum just copied from the download page goes straight into the box.
            try { if (_vm != null && Clipboard is { } c) _vm.OfferClipboard(await c.TryGetTextAsync()); }
            catch (Exception) { /* the clipboard can be busy: then the box stays empty */ }
        }

        protected override void OnClosed(EventArgs e)
        {
            if (_vm != null)
            {
                _vm.Closed -= Close;
                _vm.Stop();
            }
            base.OnClosed(e);
        }

        protected override void OnKeyDown(KeyEventArgs e)
        {
            base.OnKeyDown(e);
            if (e.Key == Key.Escape) { Close(); e.Handled = true; }
        }

        private void OnCardPressed(object? sender, PointerPressedEventArgs e)
        {
            if (!e.GetCurrentPoint(this).Properties.IsLeftButtonPressed) return;
            for (var v = e.Source as Visual; v != null && !ReferenceEquals(v, sender); v = v.GetVisualParent())
                if (v is TemplatedControl) return;
            BeginMoveDrag(e);
        }
    }
}
