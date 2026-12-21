using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.VisualTree;
using System;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.BatchDialog
{
    public partial class BatchView : Window
    {
        private BatchViewModel? _vm;

        public BatchView()
        {
            InitializeComponent();
            Fetchly.Behaviors.ClickGuard.Attach(this); // no presses meant for another app
        }

        /// <summary>Opens the batch dialog over owner; completes when it closes.</summary>
        public static Task ShowAsync(Window owner, BatchViewModel vm)
        {
            var w = new BatchView { DataContext = vm };
            w._vm = vm;
            vm.Closed += w.Close;
            w.Closed += (_, _) => vm.Closed -= w.Close;
            return w.ShowDialog(owner);
        }

        protected override void OnClosing(WindowClosingEventArgs e)
        {
            // Closing while it adds links stops adding (what was added stays).
            if (_vm is { IsRunning: true }) _vm.CancelCommand.Execute(null);
            base.OnClosing(e);
        }

        protected override void OnKeyDown(KeyEventArgs e)
        {
            base.OnKeyDown(e);
            if (e.Key == Key.Escape) { _vm?.CancelCommand.Execute(null); e.Handled = true; }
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
