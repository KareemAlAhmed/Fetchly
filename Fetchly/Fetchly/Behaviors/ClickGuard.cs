using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.Interactivity;
using Avalonia.VisualTree;
using System;

namespace Fetchly.Behaviors;

/// <summary>
/// Keeps a window's buttons from being pressed by a click or key meant for another app.
/// Fetchly's dialogs come up on their own (a browser hand-off, a finished download), over
/// whatever the user is doing, and Windows usually shows them without the focus: the next
/// click both activates the window and presses the button under it. So, as Firefox does with
/// its download dialog, buttons ignore presses (and Enter/Space) for a moment after the
/// window appears or becomes active.
/// </summary>
public static class ClickGuard
{
    public static readonly TimeSpan Delay = TimeSpan.FromSeconds(1);

    public static void Attach(Window w)
    {
        var armedAt = DateTime.MaxValue; // nothing is pressed before the window is shown
        void Arm() => armedAt = DateTime.UtcNow + Delay;
        w.Opened += (_, _) => Arm();
        w.Activated += (_, _) => Arm();

        w.AddHandler(InputElement.PointerPressedEvent, (_, e) =>
        {
            if (DateTime.UtcNow < armedAt && InButton(e.Source)) e.Handled = true;
        }, RoutingStrategies.Tunnel);
        w.AddHandler(InputElement.KeyDownEvent, (_, e) =>
        {
            if (DateTime.UtcNow < armedAt && e.Key is Key.Enter or Key.Space) e.Handled = true;
        }, RoutingStrategies.Tunnel);
    }

    private static bool InButton(object? source)
    {
        for (var v = source as Avalonia.Visual; v != null; v = v.GetVisualParent())
            if (v is Button) return true;
        return false;
    }
}
