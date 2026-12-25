using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.Threading;
using Avalonia.VisualTree;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.QueueDialog
{
    /// <summary>Makes a queue, or renames one and changes how many it runs at once.</summary>
    public partial class QueueView : Window
    {
        public QueueView()
        {
            InitializeComponent();
            Fetchly.Behaviors.ClickGuard.Attach(this); // no presses meant for another app
        }

        public QueueView(QueueViewModel vm) : this()
        {
            DataContext = vm;
            vm.Closed += saved => Close(saved);
            Opened += (_, _) => Dispatcher.UIThread.Post(() => { NameBox.Focus(); NameBox.SelectAll(); });
        }

        /// <summary>True when saved.</summary>
        public static Task<bool> ShowAsync(Window owner, QueueViewModel vm)
            => new QueueView(vm).ShowDialog<bool>(owner);

        private void OnCardPressed(object? sender, PointerPressedEventArgs e)
        {
            if (!e.GetCurrentPoint(this).Properties.IsLeftButtonPressed) return;
            for (var v = e.Source as Visual; v != null && !ReferenceEquals(v, sender); v = v.GetVisualParent())
                if (v is TemplatedControl) return;
            BeginMoveDrag(e);
        }
    }
}
