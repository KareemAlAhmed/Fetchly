using System.Windows.Input;
using Avalonia;
using Avalonia.Input;

namespace Fetchly.Behaviors
{
    public class DoubleClickBehavior : AvaloniaObject
    {
        public static readonly AttachedProperty<ICommand?> CommandProperty =
            AvaloniaProperty.RegisterAttached<DoubleClickBehavior, InputElement, ICommand?>("Command");

        public static readonly AttachedProperty<object?> CommandParameterProperty =
            AvaloniaProperty.RegisterAttached<DoubleClickBehavior, InputElement, object?>("CommandParameter");

        public static void SetCommand(InputElement e, ICommand? value) => e.SetValue(CommandProperty, value);
        public static ICommand? GetCommand(InputElement e) => e.GetValue(CommandProperty);

        public static void SetCommandParameter(InputElement e, object? value) => e.SetValue(CommandParameterProperty, value);
        public static object? GetCommandParameter(InputElement e) => e.GetValue(CommandParameterProperty);

        static DoubleClickBehavior()
        {
            CommandProperty.Changed.AddClassHandler<InputElement>(OnCommandChanged);
        }

        private static void OnCommandChanged(InputElement element, AvaloniaPropertyChangedEventArgs e)
        {
            element.DoubleTapped -= Element_DoubleTapped;
            if (e.NewValue != null)
                element.DoubleTapped += Element_DoubleTapped;
        }

        private static void Element_DoubleTapped(object? sender, TappedEventArgs e)
        {
            if (sender is not InputElement element) return;

            var command = GetCommand(element);
            var parameter = GetCommandParameter(element);

            if (command != null && command.CanExecute(parameter))
                command.Execute(parameter);
        }
    }
}