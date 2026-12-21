using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.VisualTree;
using System;

namespace Fetchly.Dialogs.WhenDoneDialog
{
    /// <summary>The countdown before the "when done" action. On top of everything, not modal.</summary>
    public partial class WhenDoneView : Window
    {
        private WhenDoneViewModel? _vm;
        private bool _ended;

        public WhenDoneView()
        {
            InitializeComponent();
        }

        public WhenDoneView(WhenDoneViewModel vm) : this()
        {
            _vm = vm;
            DataContext = vm;
            vm.Finished += _ => { _ended = true; Close(); };
        }

        protected override void OnClosed(EventArgs e)
        {
            // Closed another way (Alt+F4): that is a cancel.
            if (!_ended) _vm?.CancelCommand.Execute(null);
            base.OnClosed(e);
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
