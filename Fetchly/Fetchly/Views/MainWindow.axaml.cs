using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.VisualTree;
using Fetchly.Controls;
using Fetchly.Settings;
using Fetchly.ViewModels;
using System;
using System.Collections.Generic;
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

    // ---------- the list's selection and the right-click menus ----------

    private MainViewModel? _vm;

    protected override void OnDataContextChanged(EventArgs e)
    {
        base.OnDataContextChanged(e);
        if (_vm != null) _vm.SelectRequested -= SelectRows;
        _vm = DataContext as MainViewModel;
        if (_vm != null) _vm.SelectRequested += SelectRows;
    }

    private void OnJobsSelectionChanged(object? sender, SelectionChangedEventArgs e)
        => _vm?.OnListSelection(JobsList.Selection.SelectedItems.OfType<JobRowViewModel>());

    /// <summary>Puts the selection back after the rows moved (the list drops moved rows from it).</summary>
    private void SelectRows(IReadOnlyList<JobRowViewModel> rows)
    {
        var sel = JobsList.Selection;
        if (sel.SelectedItems.OfType<JobRowViewModel>().ToHashSet().SetEquals(rows)) return;
        sel.BeginBatchUpdate();
        sel.Clear();
        foreach (var r in rows)
            if (_vm!.Rows.IndexOf(r) is var i and >= 0) sel.Select(i);
        sel.EndBatchUpdate();
    }

    private void OnJobsContextRequested(object? sender, ContextRequestedEventArgs e)
    {
        e.Handled = true;
        if (_vm == null || RowUnder(e) is not { DataContext: JobRowViewModel row } item) return;   // empty space: no menu
        // On a selected row the menu is for the whole selection; on another one, for that one alone.
        if (!_vm.SelectedRows.Contains(row)) JobsList.SelectedItem = row;
        ShowMenu(_vm.MenuFor(_vm.SelectedRows), item, e);
    }

    private void OnQueuesContextRequested(object? sender, ContextRequestedEventArgs e)
    {
        e.Handled = true;
        if (_vm == null) return;
        var item = RowUnder(e);
        ShowMenu(_vm.MenuFor(item?.DataContext as QueueItem), item ?? (Control)sender!, e);
    }

    private static ListBoxItem? RowUnder(ContextRequestedEventArgs e)
        => (e.Source as Visual)?.FindAncestorOfType<ListBoxItem>(includeSelf: true);

    /// <summary>At the pointer, or under the row when the keyboard asked (Menu key, Shift+F10).</summary>
    private static void ShowMenu(IReadOnlyList<MenuCommand> commands, Control at, ContextRequestedEventArgs e)
    {
        if (commands.Count == 0) return;
        var menu = new MenuFlyout();
        foreach (var c in commands) menu.Items.Add(ItemFor(c));
        if (e.TryGetPosition(at, out _)) menu.ShowAt(at, showAtPointer: true);
        else
        {
            menu.Placement = PlacementMode.BottomEdgeAlignedLeft;
            menu.ShowAt(at);
        }
    }

    private static Control ItemFor(MenuCommand c)
    {
        if (ReferenceEquals(c, MenuCommand.Separator)) return new Separator();
        var item = new MenuItem { Header = new TextBlock { Text = c.Text }, IsEnabled = c.Enabled };
        Avalonia.Automation.AutomationProperties.SetName(item, c.Text);
        var icon = c.Checked ? Icons.Check : c.Icon;
        if (icon != null) item.Icon = new StrokeIcon { Data = icon, Width = 16, Height = 16 };
        if (c.Children != null)
            foreach (var child in c.Children) item.Items.Add(ItemFor(child));
        if (c.Run is { } run) item.Click += (_, _) => _ = run();
        return item;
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
