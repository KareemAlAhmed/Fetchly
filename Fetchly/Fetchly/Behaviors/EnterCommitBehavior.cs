using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.VisualTree;
using System.Collections.Generic;
using System.Windows.Input;
using System.Linq;
namespace Fetchly.Behaviors
{
    public class EnterCommitBehavior : AvaloniaObject
    {
        public static readonly AttachedProperty<bool> EnableProperty =
            AvaloniaProperty.RegisterAttached<EnterCommitBehavior, TextBox, bool>("Enable");

        public static readonly AttachedProperty<ICommand?> CommandProperty =
            AvaloniaProperty.RegisterAttached<EnterCommitBehavior, TextBox, ICommand?>("Command");

        public static readonly AttachedProperty<object?> CommandParameterProperty =
            AvaloniaProperty.RegisterAttached<EnterCommitBehavior, TextBox, object?>("CommandParameter");
        private static readonly HashSet<TextBox> _committing = new();
        public static void SetEnable(TextBox t, bool value) => t.SetValue(EnableProperty, value);
        public static bool GetEnable(TextBox t) => t.GetValue(EnableProperty);

        public static void SetCommand(TextBox t, ICommand? value) => t.SetValue(CommandProperty, value);
        public static ICommand? GetCommand(TextBox t) => t.GetValue(CommandProperty);

        public static void SetCommandParameter(TextBox t, object? value) => t.SetValue(CommandParameterProperty, value);
        public static object? GetCommandParameter(TextBox t) => t.GetValue(CommandParameterProperty);

        static EnterCommitBehavior()
        {
            EnableProperty.Changed.AddClassHandler<TextBox>(OnEnableChanged);
        }

        private static void OnEnableChanged(TextBox tb, AvaloniaPropertyChangedEventArgs e)
        {
            // Always detach first so toggling can't double-subscribe
            tb.KeyDown -= OnKeyDown;
            tb.LostFocus -= OnLostFocus;

            if (e.NewValue is true)
            {
                tb.KeyDown += OnKeyDown;
                tb.LostFocus += OnLostFocus;
            }
        }

        private static void OnKeyDown(object? sender, KeyEventArgs e)
        {
            if (e.Key != Key.Enter || sender is not TextBox tb) return;
            e.Handled = true;

            Commit(tb);

            // Move focus away (visual only); suppress the LostFocus commit it will trigger
            _committing.Add(tb);
            try
            {
                tb.GetVisualAncestors().OfType<InputElement>().FirstOrDefault(a => a.Focusable)?.Focus();
            }
            finally
            {
                _committing.Remove(tb);
            }
        }
        private static void OnLostFocus(object? sender, Avalonia.Interactivity.RoutedEventArgs e)
        {
            if (sender is TextBox tb && !_committing.Contains(tb))
                Commit(tb);
        }
        private static void Commit(TextBox tb)
        {
            // No UpdateSource() in Avalonia: TextBox.Text bindings already push to the
            // source on every change by default, so the source is current at this point.
            var command = GetCommand(tb);
            var parameter = GetCommandParameter(tb) ?? tb.DataContext;
            if (command != null && command.CanExecute(parameter))
                command.Execute(parameter);
        }
    }
}