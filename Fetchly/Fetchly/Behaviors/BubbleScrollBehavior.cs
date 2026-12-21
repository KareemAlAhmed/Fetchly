// BubbleScrollBehavior.cs
using System;
using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.Interactivity;
using Avalonia.VisualTree;

namespace Fetchly.Behaviors
{
    // Not static: Avalonia's generic RegisterAttached needs a non-static owner type.
    public class BubbleScrollBehavior : AvaloniaObject
    {
        public static readonly AttachedProperty<bool> IsEnabledProperty =
            AvaloniaProperty.RegisterAttached<BubbleScrollBehavior, ScrollViewer, bool>("IsEnabled");

        public static bool GetIsEnabled(ScrollViewer element) => element.GetValue(IsEnabledProperty);
        public static void SetIsEnabled(ScrollViewer element, bool value) => element.SetValue(IsEnabledProperty, value);

        static BubbleScrollBehavior()
        {
            IsEnabledProperty.Changed.AddClassHandler<ScrollViewer>(OnIsEnabledChanged);
        }

        private static void OnIsEnabledChanged(ScrollViewer scrollViewer, AvaloniaPropertyChangedEventArgs e)
        {
            if (e.NewValue is true)
                scrollViewer.AddHandler(InputElement.PointerWheelChangedEvent, OnPointerWheelChanged, RoutingStrategies.Tunnel);
            else
                scrollViewer.RemoveHandler(InputElement.PointerWheelChangedEvent, OnPointerWheelChanged);
        }

        private static void OnPointerWheelChanged(object? sender, PointerWheelEventArgs e)
        {
            if (sender is not ScrollViewer scrollViewer) return;

            bool scrollingUp = e.Delta.Y > 0;
            bool atTop = scrollViewer.Offset.Y <= 0;
            bool atBottom = scrollViewer.Offset.Y >= scrollViewer.Extent.Height - scrollViewer.Viewport.Height;

            // At the edge in the scroll direction: hand the scroll to the parent
            if ((scrollingUp && atTop) || (!scrollingUp && atBottom))
            {
                var parent = scrollViewer.FindAncestorOfType<ScrollViewer>();
                if (parent != null)
                {
                    e.Handled = true; // inner viewer shouldn't consume it

                    const double step = 50; // pixels per wheel notch; tweak to taste
                    parent.Offset = new Vector(
                        parent.Offset.X,
                        Math.Max(0, parent.Offset.Y - e.Delta.Y * step));
                }
            }
        }
    }
}