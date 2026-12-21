using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.Input.Platform;
using Avalonia.Interactivity;
using Avalonia.VisualTree;
using System.Linq;
using System.Text.RegularExpressions;
using Avalonia.Input.Platform;
namespace Fetchly.Behaviors
{
    public class NumericTextBoxBehavior : AvaloniaObject
    {
        private static readonly Regex NonDigitPattern = new("[^0-9]+", RegexOptions.Compiled);

        public static readonly AttachedProperty<bool> IsNumericOnlyProperty =
            AvaloniaProperty.RegisterAttached<NumericTextBoxBehavior, Control, bool>("IsNumericOnly");

        public static bool GetIsNumericOnly(Control c) => c.GetValue(IsNumericOnlyProperty);
        public static void SetIsNumericOnly(Control c, bool value) => c.SetValue(IsNumericOnlyProperty, value);

        static NumericTextBoxBehavior()
        {
            IsNumericOnlyProperty.Changed.AddClassHandler<Control>(OnIsNumericOnlyChanged);
        }

        private static void OnIsNumericOnlyChanged(Control control, AvaloniaPropertyChangedEventArgs e)
        {
            bool enable = e.NewValue is true;

            switch (control)
            {
                case TextBox textBox:
                    Attach(textBox, enable);
                    break;

                case ComboBox comboBox:
                    comboBox.Loaded -= ComboBox_Loaded;
                    if (enable)
                    {
                        // The inner TextBox only exists once the template is applied
                        if (comboBox.IsLoaded) HookComboBox(comboBox, true);
                        else comboBox.Loaded += ComboBox_Loaded;
                    }
                    else
                    {
                        HookComboBox(comboBox, false);
                    }
                    break;
            }
        }

        private static void ComboBox_Loaded(object? sender, RoutedEventArgs e)
        {
            var comboBox = (ComboBox)sender!;
            comboBox.Loaded -= ComboBox_Loaded;
            HookComboBox(comboBox, true);
        }

        private static void HookComboBox(ComboBox comboBox, bool enable)
        {
            var inner = comboBox.GetVisualDescendants()
                                .OfType<TextBox>()
                                .FirstOrDefault(t => t.Name == "PART_EditableTextBox");
            if (inner != null)
                Attach(inner, enable);
        }

        private static void Attach(TextBox textBox, bool enable)
        {
            // Detach first to avoid double-subscribing
            textBox.RemoveHandler(InputElement.TextInputEvent, OnTextInput);
            textBox.RemoveHandler(InputElement.KeyDownEvent, OnKeyDown);
            textBox.RemoveHandler(TextBox.PastingFromClipboardEvent, OnPastingFromClipboard);

            if (!enable) return;

            textBox.AddHandler(InputElement.TextInputEvent, OnTextInput, RoutingStrategies.Tunnel);
            textBox.AddHandler(InputElement.KeyDownEvent, OnKeyDown, RoutingStrategies.Tunnel);
            textBox.AddHandler(TextBox.PastingFromClipboardEvent, OnPastingFromClipboard, RoutingStrategies.Bubble);
        }

        private static void OnTextInput(object? sender, TextInputEventArgs e)
        {
            e.Handled = e.Text != null && NonDigitPattern.IsMatch(e.Text);
        }

        private static void OnKeyDown(object? sender, KeyEventArgs e)
        {
            if (e.Key == Key.Space)
                e.Handled = true;
        }

        // Avalonia's clipboard read is async, so we can't "cancel" a paste after the fact
        // like WPF. Instead we take over the paste: block the default, validate, then insert.
        private static async void OnPastingFromClipboard(object? sender, RoutedEventArgs e)
        {
            if (sender is not TextBox textBox) return;
            e.Handled = true;

            var clipboard = TopLevel.GetTopLevel(textBox)?.Clipboard;
            if (clipboard == null) return;

            string? pasted = await clipboard.TryGetTextAsync();
            if (string.IsNullOrEmpty(pasted) || NonDigitPattern.IsMatch(pasted))
                return; // reject the whole paste, same as the WPF version

            textBox.SelectedText = pasted; // replaces selection, or inserts at caret
        }
    }
}