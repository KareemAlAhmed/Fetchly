using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Input;
using Avalonia.VisualTree;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.FileExistsDialog
{
    /// <summary>Asks what to do when the file name is taken (the "Ask" setting).</summary>
    public partial class FileExistsView : Window
    {
        public FileExistsView()
        {
            InitializeComponent();
            Fetchly.Behaviors.ClickGuard.Attach(this); // no presses meant for another app
        }

        public FileExistsView(FileExistsViewModel vm) : this()
        {
            DataContext = vm;
            vm.Chosen += choice => Close(choice);
        }

        /// <summary>"rename", "overwrite", or null for cancel (Esc and Alt+F4 included).</summary>
        public static Task<string?> AskAsync(Window owner, string fileName, string folder)
            => new FileExistsView(new FileExistsViewModel(fileName, folder)).ShowDialog<string?>(owner);

        private void OnCardPressed(object? sender, PointerPressedEventArgs e)
        {
            if (!e.GetCurrentPoint(this).Properties.IsLeftButtonPressed) return;
            for (var v = e.Source as Visual; v != null && !ReferenceEquals(v, sender); v = v.GetVisualParent())
                if (v is TemplatedControl) return;
            BeginMoveDrag(e);
        }
    }
}
