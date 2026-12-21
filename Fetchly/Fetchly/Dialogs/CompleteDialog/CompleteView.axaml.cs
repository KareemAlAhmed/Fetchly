using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.VisualTree;
using System;

namespace Fetchly.Dialogs.CompleteDialog
{
    /// <summary>"Download complete". Not modal, so it never blocks the main window.</summary>
    public partial class CompleteView : Window
    {
        private CompleteViewModel? _vm;

        public CompleteView()
        {
            InitializeComponent();
            Fetchly.Behaviors.ClickGuard.Attach(this); // no presses meant for another app
        }

        public CompleteView(CompleteViewModel vm) : this()
        {
            _vm = vm;
            DataContext = vm;
            vm.Closed += Close;
        }

        protected override void OnClosed(EventArgs e)
        {
            if (_vm != null) _vm.Closed -= Close;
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
