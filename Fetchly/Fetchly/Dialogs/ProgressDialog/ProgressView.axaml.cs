using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.Interactivity;
using Avalonia.VisualTree;
using System;

namespace Fetchly.Dialogs.ProgressDialog
{
    /// <summary>A download's own progress window. Not modal: several can be open beside the main window.</summary>
    public partial class ProgressView : Window
    {
        private ProgressViewModel? _vm;

        public ProgressView()
        {
            InitializeComponent();
        }

        public ProgressView(ProgressViewModel vm) : this()
        {
            _vm = vm;
            DataContext = vm;
            vm.Closed += Close;
        }

        protected override void OnClosed(EventArgs e)
        {
            if (_vm != null)
            {
                _vm.Closed -= Close;
                _vm.Detach();
            }
            base.OnClosed(e);
        }

        protected override void OnKeyDown(KeyEventArgs e)
        {
            base.OnKeyDown(e);
            if (e.Key == Key.Escape) { Close(); e.Handled = true; }
        }

        private void OnMinimize(object? sender, RoutedEventArgs e) => WindowState = WindowState.Minimized;

        private void OnCardPressed(object? sender, PointerPressedEventArgs e)
        {
            if (!e.GetCurrentPoint(this).Properties.IsLeftButtonPressed) return;
            for (var v = e.Source as Visual; v != null && !ReferenceEquals(v, sender); v = v.GetVisualParent())
                if (v is TemplatedControl) return;
            BeginMoveDrag(e);
        }
    }
}
