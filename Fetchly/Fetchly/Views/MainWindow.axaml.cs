using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.VisualTree;
using Fetchly.Settings;
using Fetchly.ViewModels;
using System;
using System.Linq;

namespace Fetchly.Views;

public partial class MainWindow : Window
{
    // The window's last normal (not maximized or minimized) place: what is saved, so a
    // maximized window comes back maximized and un-maximizes to where it was.
    private PixelPoint _normalPos;
    private Size _normalSize;
    private bool _placeKnown;

    public MainWindow()
    {
        InitializeComponent();
        RestorePlace();
        PositionChanged += (_, _) => NotePlace();
        Resized += (_, _) => NotePlace();
    }

    /// <summary>Puts the window where it was last time, unless that is off every screen now
    /// (a monitor unplugged): then it opens centred, at its usual size.</summary>
    private void RestorePlace()
    {
        if (AppSettings.LoadWindowPlace() is not { } p) return;
        var w = Math.Max(p.W, MinWidth);
        var h = Math.Max(p.H, MinHeight);
        var scaling = Screens.ScreenFromPoint(new PixelPoint(p.X, p.Y))?.Scaling ?? 1.0;
        var rect = new PixelRect(p.X, p.Y, (int)(w * scaling), (int)(h * scaling));
        // At least a 200 x 100 piece of the title bar area must be on a screen, to grab it by.
        var grip = new PixelRect(p.X, p.Y, Math.Min(rect.Width, 200), 100);
        if (!Screens.All.Any(s => s.WorkingArea.Intersect(grip).Width >= Math.Min(rect.Width, 200) / 2 &&
                                  s.WorkingArea.Intersect(grip).Height >= 50))
            return;
        Width = w;
        Height = h;
        WindowStartupLocation = WindowStartupLocation.Manual;
        Position = new PixelPoint(p.X, p.Y);
        _normalPos = Position;
        _normalSize = new Size(w, h);
        _placeKnown = true;
        if (p.Max) WindowState = WindowState.Maximized;
    }

    // Maximizing moves and resizes the window before WindowState says Maximized: a new
    // place counts only once the window is still normal a moment later.
    private Avalonia.Threading.DispatcherTimer? _settle;

    private void NotePlace()
    {
        if (WindowState != WindowState.Normal || !IsVisible) return;
        _settle ??= new Avalonia.Threading.DispatcherTimer(TimeSpan.FromMilliseconds(400),
            Avalonia.Threading.DispatcherPriority.Background, (_, _) => { _settle!.Stop(); TakePlace(); });
        _settle.Stop();
        _settle.Start();
    }

    private void TakePlace()
    {
        if (WindowState != WindowState.Normal || !IsVisible) return;
        _normalPos = Position;
        _normalSize = new Size(Width, Height);
        _placeKnown = true;
    }

    protected override void OnClosing(WindowClosingEventArgs e)
    {
        base.OnClosing(e);
        if (e.Cancel) return;
        _settle?.Stop();
        TakePlace();
        if (_placeKnown)
            AppSettings.SaveWindowPlace(_normalPos.X, _normalPos.Y, _normalSize.Width, _normalSize.Height,
                WindowState == WindowState.Maximized);
        // The user closed the window (its X, Alt+F4): Fetchly stays in the tray, downloads carry on.
        // Quitting (the tray's Quit, "When done: Close Fetchly", an update, Windows signing out) closes it for real.
        if (e.CloseReason == WindowCloseReason.WindowClosing && AppSettings.LoadCloseToTray())
        {
            e.Cancel = true;
            Hide();
        }
    }

    // Double-clicking a download opens its progress window (a finished one opens the file).
    private void OnJobDoubleTapped(object? sender, TappedEventArgs e)
    {
        var item = (e.Source as Avalonia.Visual)?.FindAncestorOfType<ListBoxItem>(includeSelf: true);
        if (item?.DataContext is JobRowViewModel row && DataContext is MainViewModel vm)
            vm.OpenProgressCommand.Execute(row);
    }
}
