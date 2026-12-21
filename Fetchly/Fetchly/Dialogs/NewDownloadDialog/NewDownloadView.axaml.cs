using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.VisualTree;
using System;
using System.ComponentModel;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.NewDownloadDialog
{
    public partial class NewDownloadView : Window
    {
        private NewDownloadViewModel? _vm;
        private bool _started;

        public NewDownloadView()
        {
            InitializeComponent();
            Fetchly.Behaviors.ClickGuard.Attach(this); // no presses meant for another app
            // Seen before the default button acts on Enter: the log tells a key from a click.
            AddHandler(KeyDownEvent, (_, e) =>
            {
                if (e.Key is Key.Enter or Key.Space && _vm != null) _vm.LastKeyAt = DateTime.UtcNow;
            }, Avalonia.Interactivity.RoutingStrategies.Tunnel);
            AddHandler(PointerPressedEvent, (_, e) =>
            {
                if (_vm != null) { _vm.LastPointerAt = DateTime.UtcNow; _vm.LastPointerKind = e.Pointer.Type.ToString(); }
            }, Avalonia.Interactivity.RoutingStrategies.Tunnel, handledEventsToo: true);
        }

        /// <summary>Shows the dialog over owner (alone when null); true when a download was started or added for later.</summary>
        public static async Task<bool> ShowAsync(Window? owner, NewDownloadViewModel vm)
        {
            var dialog = new NewDownloadView { DataContext = vm };
            await DialogHost.ShowAsync(dialog, owner);
            return dialog._started;
        }

        protected override void OnOpened(EventArgs e)
        {
            base.OnOpened(e);
            if (_vm != null) _vm.OpenedAt = DateTime.UtcNow;
            NameBox.Focus();
            NameBox.SelectAll();
        }

        protected override void OnDataContextChanged(EventArgs e)
        {
            base.OnDataContextChanged(e);
            if (_vm != null) Unhook(_vm);
            _vm = DataContext as NewDownloadViewModel;
            if (_vm != null)
            {
                _vm.Closed += OnVmClosed;
                _vm.PropertyChanged += OnVmChanged;
                _vm.PickFolder = start => FolderPicker.PickAsync(this, start, "Save the download in");
            }
        }

        private void Unhook(NewDownloadViewModel vm)
        {
            vm.Closed -= OnVmClosed;
            vm.PropertyChanged -= OnVmChanged;
            vm.PickFolder = null;
        }

        private void OnVmClosed(bool started)
        {
            _started = started;
            Close();
        }

        // The new category's box gets the focus when it appears.
        private void OnVmChanged(object? sender, PropertyChangedEventArgs e)
        {
            if (e.PropertyName == nameof(NewDownloadViewModel.IsAddingCategory) && _vm?.IsAddingCategory == true)
                Avalonia.Threading.Dispatcher.UIThread.Post(() => CategoryBox.Focus());
        }

        protected override void OnClosed(EventArgs e)
        {
            if (_vm != null)
            {
                _vm.CancelPlan();
                Unhook(_vm);
            }
            base.OnClosed(e);
        }

        protected override void OnKeyDown(KeyEventArgs e)
        {
            base.OnKeyDown(e);
            if (e.Key == Key.Escape && !e.Handled) { Close(); e.Handled = true; }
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
