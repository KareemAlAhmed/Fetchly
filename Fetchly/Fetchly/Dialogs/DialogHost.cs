using Avalonia.Controls;
using Avalonia.Threading;
using System.Threading.Tasks;

namespace Fetchly.Dialogs
{
    /// <summary>
    /// Shows a dialog over its owner (modal, as usual), or with no owner at all: then it stands
    /// alone, centred on the screen, in the taskbar and in front. A download handed over by the
    /// browser (or a copied link) opens its dialog alone: an owned dialog would drag the main
    /// window up with it, and could not show at all while that window is minimized or hidden.
    /// </summary>
    public static class DialogHost
    {
        public static Task ShowAsync(Window dialog, Window? owner)
        {
            if (owner != null) return dialog.ShowDialog(owner);
            dialog.ShowInTaskbar = true;
            dialog.WindowStartupLocation = WindowStartupLocation.CenterScreen;
            var closed = new TaskCompletionSource();
            dialog.Closed += (_, _) => closed.TrySetResult();
            dialog.Show();
            BringToFront(dialog);
            return closed.Task;
        }

        /// <summary>Windows keeps the focus where it is when a background app opens a window: a moment
        /// on top makes it seen, once now and once after the window has settled.</summary>
        public static void BringToFront(Window w)
        {
            w.Activate();
            w.Topmost = true;
            w.Topmost = false;
            Dispatcher.UIThread.Post(() =>
            {
                if (!w.IsVisible) return;
                w.Topmost = true;
                w.Topmost = false;
                w.Activate();
            }, DispatcherPriority.Background);
        }
    }
}
