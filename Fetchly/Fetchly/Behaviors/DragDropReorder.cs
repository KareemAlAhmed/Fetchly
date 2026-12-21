using Avalonia;
using Avalonia.Animation;
using Avalonia.Animation.Easings;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.Media.Transformation;
using Avalonia.Styling;
using Avalonia.VisualTree;
using System;
using System.Collections;
using System.Collections.Generic;
using System.Linq;
using System.Runtime.CompilerServices;
using System.Threading;
using System.Windows.Input;

namespace Fetchly.Behaviors
{
    public class DragDropReorder : AvaloniaObject
    {
        private static readonly DataFormat<string> DragFormat =
     DataFormat.CreateStringApplicationFormat("map3.dragdropreorder.item");
        private const double MinDragDistance = 4;
        private static readonly TimeSpan AnimationDuration = TimeSpan.FromMilliseconds(220);

        public static readonly AttachedProperty<bool> IsEnabledProperty =
            AvaloniaProperty.RegisterAttached<DragDropReorder, ItemsControl, bool>("IsEnabled");

        public static readonly AttachedProperty<ICommand?> ReorderedCommandProperty =
            AvaloniaProperty.RegisterAttached<DragDropReorder, ItemsControl, ICommand?>("ReorderedCommand");

        // Name of a bool property on each data item that gates whether it can be dragged.
        // Items whose type has no such property are draggable by default.
        public static readonly AttachedProperty<string> DraggablePropertyNameProperty =
            AvaloniaProperty.RegisterAttached<DragDropReorder, ItemsControl, string>("DraggablePropertyName", "IsDraggable");

        private static readonly AttachedProperty<Point?> DragStartPointProperty =
            AvaloniaProperty.RegisterAttached<DragDropReorder, ItemsControl, Point?>("DragStartPoint");
        private static readonly Dictionary<ItemsControl, PointerPressedEventArgs> _pressedArgs = new();
        public static void SetIsEnabled(ItemsControl c, bool v) => c.SetValue(IsEnabledProperty, v);
        public static bool GetIsEnabled(ItemsControl c) => c.GetValue(IsEnabledProperty);

        public static void SetReorderedCommand(ItemsControl c, ICommand? v) => c.SetValue(ReorderedCommandProperty, v);
        public static ICommand? GetReorderedCommand(ItemsControl c) => c.GetValue(ReorderedCommandProperty);

        public static void SetDraggablePropertyName(ItemsControl c, string v) => c.SetValue(DraggablePropertyNameProperty, v);
        public static string GetDraggablePropertyName(ItemsControl c) => c.GetValue(DraggablePropertyNameProperty);

        // Per-ItemsControl state
        private static readonly Dictionary<ItemsControl, object> _draggedItem = new();
        private static readonly Dictionary<ItemsControl, object> _lastTargetItem = new();
        private static readonly ConditionalWeakTable<Control, CancellationTokenSource> _running = new();

        static DragDropReorder()
        {
            IsEnabledProperty.Changed.AddClassHandler<ItemsControl>(OnIsEnabledChanged);
        }

        private static void OnIsEnabledChanged(ItemsControl itemsControl, AvaloniaPropertyChangedEventArgs e)
        {
            itemsControl.RemoveHandler(InputElement.PointerPressedEvent, OnPointerPressed);
            itemsControl.RemoveHandler(InputElement.PointerMovedEvent, OnPointerMoved);
            itemsControl.RemoveHandler(DragDrop.DragOverEvent, OnDragOver);
            itemsControl.RemoveHandler(DragDrop.DragLeaveEvent, OnDragLeave);
            itemsControl.RemoveHandler(DragDrop.DropEvent, OnDrop);

            if (e.NewValue is not true) return;

            DragDrop.SetAllowDrop(itemsControl, true);
            itemsControl.AddHandler(InputElement.PointerPressedEvent, OnPointerPressed, Avalonia.Interactivity.RoutingStrategies.Tunnel);
            itemsControl.AddHandler(InputElement.PointerMovedEvent, OnPointerMoved, Avalonia.Interactivity.RoutingStrategies.Tunnel);
            itemsControl.AddHandler(DragDrop.DragOverEvent, OnDragOver);
            itemsControl.AddHandler(DragDrop.DragLeaveEvent, OnDragLeave);
            itemsControl.AddHandler(DragDrop.DropEvent, OnDrop);
        }

        // ── Drag start ───────────────────────────────────────────────────────

        private static void OnPointerPressed(object? sender, PointerPressedEventArgs e)
        {
            if (sender is not ItemsControl itemsControl) return;
            if (!e.GetCurrentPoint(itemsControl).Properties.IsLeftButtonPressed) return;

            var container = FindContainer(itemsControl, e.Source as Visual);
            if (container != null)
            {
                int index = itemsControl.IndexFromContainer(container);
                if (itemsControl.ItemsSource is IList list && index >= 0 && index < list.Count &&
                    !IsItemDraggable(itemsControl, list[index]))
                {
                    itemsControl.SetValue(DragStartPointProperty, (Point?)null);
                    _pressedArgs.Remove(itemsControl);
                    return; // this item opted out
                }
            }

            itemsControl.SetValue(DragStartPointProperty, (Point?)e.GetPosition(itemsControl));
            _pressedArgs[itemsControl] = e; // needed later to start the drag
        }

        private static bool IsItemDraggable(ItemsControl itemsControl, object? data)
        {
            if (data == null) return false;

            string propertyName = GetDraggablePropertyName(itemsControl);
            if (string.IsNullOrEmpty(propertyName)) return true;

            var property = data.GetType().GetProperty(propertyName);
            if (property == null || property.PropertyType != typeof(bool))
                return true;

            return property.GetValue(data) is bool b && b;
        }

        private static async void OnPointerMoved(object? sender, PointerEventArgs e)
        {
            if (sender is not ItemsControl itemsControl) return;
            if (!e.GetCurrentPoint(itemsControl).Properties.IsLeftButtonPressed) return;
            if (itemsControl.GetValue(DragStartPointProperty) is not Point start) return;

            var current = e.GetPosition(itemsControl);
            if (Math.Abs(current.X - start.X) < MinDragDistance &&
                Math.Abs(current.Y - start.Y) < MinDragDistance)
                return;

            itemsControl.SetValue(DragStartPointProperty, (Point?)null);
            if (!_pressedArgs.TryGetValue(itemsControl, out var pressedArgs)) return;
            _pressedArgs.Remove(itemsControl);
            var container = FindContainer(itemsControl, e.Source as Visual);
            if (container == null) return;

            int index = itemsControl.IndexFromContainer(container);
            if (itemsControl.ItemsSource is not IList list || index < 0 || index >= list.Count) return;

            object? data = list[index];
            if (data == null) return;

            _draggedItem[itemsControl] = data;
            container.Opacity = 0.35; // dim the item being dragged

            _draggedItem[itemsControl] = data;
            container.Opacity = 0.35;

            using var transfer = new DataTransfer();
            transfer.Add(DataTransferItem.Create(DragFormat, "1")); // marker only; real item is in _draggedItem

            try
            {
                await DragDrop.DoDragDropAsync(pressedArgs, transfer, DragDropEffects.Move);
            }
            finally
            {
                // The container may have been recreated during the drag; restore whichever is current
                container.Opacity = 1.0;
                int now = list.IndexOf(data);
                if (now >= 0 && itemsControl.ContainerFromIndex(now) is Control current2)
                    current2.Opacity = 1.0;

                _draggedItem.Remove(itemsControl);
                _lastTargetItem.Remove(itemsControl);
            }
        }

        // ── Live reorder while dragging ─────────────────────────────────────


        private static void OnDragOver(object? sender, DragEventArgs e)
        {
            if (sender is not ItemsControl itemsControl) return;

            if (!e.DataTransfer.Formats.Contains(DragFormat) ||
    !_draggedItem.TryGetValue(itemsControl, out var draggedData))
            {
                e.DragEffects = DragDropEffects.None;
                e.Handled = true;
                return;
            }
            e.DragEffects = DragDropEffects.Move;
            e.Handled = true;

            var targetContainer = FindContainer(itemsControl, e.Source as Visual);
            if (targetContainer == null) return;

            if (itemsControl.ItemsSource is not IList list) return;

            int targetIndex = itemsControl.IndexFromContainer(targetContainer);
            if (targetIndex < 0 || targetIndex >= list.Count) return;

            object? targetData = list[targetIndex];
            if (targetData == null || Equals(targetData, draggedData)) return;

            // Don't re-trigger a move on every pointer tick over the same target
            if (_lastTargetItem.TryGetValue(itemsControl, out var lastTarget) && Equals(lastTarget, targetData))
                return;

            int oldIndex = list.IndexOf(draggedData);
            int newIndex = list.IndexOf(targetData);
            if (oldIndex < 0 || newIndex < 0 || oldIndex == newIndex) return;

            _lastTargetItem[itemsControl] = targetData;

            // FLIP: First (capture), Last (mutate + layout), Invert/Play (animate the delta)
            var before = CapturePositions(itemsControl, list);

            list.RemoveAt(oldIndex);
            list.Insert(newIndex, draggedData);
            itemsControl.UpdateLayout();

            AnimateDisplaced(itemsControl, list, before);

            // The dragged item's container may be new — keep it dimmed
            if (itemsControl.ContainerFromIndex(list.IndexOf(draggedData)) is Control dragged)
                dragged.Opacity = 0.35;
        }
        private static void OnDragLeave(object? sender, DragEventArgs e)
        {
            if (sender is ItemsControl itemsControl)
                _lastTargetItem.Remove(itemsControl);
        }

        private static void OnDrop(object? sender, DragEventArgs e)
        {
            if (sender is not ItemsControl itemsControl) return;
            // Reorder already happened live during DragOver — just notify for persistence.
            GetReorderedCommand(itemsControl)?.Execute(null);
            e.Handled = true;
        }

        // ── FLIP animation ───────────────────────────────────────────────────

        private static Dictionary<object, Point> CapturePositions(ItemsControl itemsControl, IList list)
        {
            var positions = new Dictionary<object, Point>();
            for (int i = 0; i < list.Count; i++)
            {
                if (list[i] is { } item && itemsControl.ContainerFromIndex(i) is Control c)
                    positions[item] = c.Bounds.Position; // layout position, ignores RenderTransform
            }
            return positions;
        }

        private static void AnimateDisplaced(ItemsControl itemsControl, IList list, Dictionary<object, Point> before)
        {
            for (int i = 0; i < list.Count; i++)
            {
                if (list[i] is not { } item) continue;
                if (itemsControl.ContainerFromIndex(i) is not Control container) continue;
                if (!before.TryGetValue(item, out var oldPos)) continue;

                var newPos = container.Bounds.Position;
                if (oldPos != newPos)
                    AnimateMove(container, oldPos, newPos);
            }
        }

        private static async void AnimateMove(Control container, Point oldPos, Point newPos)
        {
            // Cancel any in-flight slide on this container (fast dragging)
            if (_running.TryGetValue(container, out var previous))
            {
                previous.Cancel();
                _running.Remove(container);
            }
            var cts = new CancellationTokenSource();
            _running.Add(container, cts);

            double dx = oldPos.X - newPos.X;
            double dy = oldPos.Y - newPos.Y;

            var from = TransformOperations.CreateBuilder(1);
            from.AppendTranslate(dx, dy);
            var to = TransformOperations.CreateBuilder(1);
            to.AppendTranslate(0, 0);

            var animation = new Animation
            {
                Duration = AnimationDuration,
                Easing = new QuadraticEaseOut(),
                Children =
                {
                    new KeyFrame
                    {
                        Cue = new Cue(0d),
                        Setters = { new Setter(Visual.RenderTransformProperty, from.Build()) }
                    },
                    new KeyFrame
                    {
                        Cue = new Cue(1d),
                        Setters = { new Setter(Visual.RenderTransformProperty, to.Build()) }
                    }
                }
            };

            try
            {
                await animation.RunAsync(container, cts.Token);
            }
            catch (OperationCanceledException) { }
            finally
            {
                if (_running.TryGetValue(container, out var current) && current == cts)
                    _running.Remove(container);
            }
        }

        // ── Helpers ──────────────────────────────────────────────────────────

        private static Control? FindContainer(ItemsControl itemsControl, Visual? source)
        {
            while (source != null)
            {
                if (source is Control c && itemsControl.IndexFromContainer(c) >= 0)
                    return c;

                source = source.GetVisualParent();
            }
            return null;
        }
    }
}