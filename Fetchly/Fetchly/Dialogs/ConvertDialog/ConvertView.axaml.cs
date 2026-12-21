using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.VisualTree;
using System;

namespace Fetchly.Dialogs.ConvertDialog
{
    /// <summary>The converter. Not modal: downloads can be watched while it works.</summary>
    public partial class ConvertView : Window
    {
        private ConvertViewModel? _vm;

        public ConvertView()
        {
            InitializeComponent();
        }

        public ConvertView(ConvertViewModel vm) : this()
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
                _vm.Stop();   // closed while converting: stop ffmpeg and drop the unfinished file
            }
            base.OnClosed(e);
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
