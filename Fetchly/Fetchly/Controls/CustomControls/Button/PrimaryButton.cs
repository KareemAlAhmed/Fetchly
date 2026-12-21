using Avalonia;
using Avalonia.Controls;
using Avalonia.Media;

namespace Fetchly.Controls.CustomControls
{
    /// <summary>
    /// Templated button. Its template lives in Themes/CustomControls.axaml
    /// (the Avalonia equivalent of the WPF Generic.xaml entry).
    /// </summary>
    public class PrimaryButton : Button
    {
        public static readonly StyledProperty<IBrush?> HoverBackgroundProperty =
            AvaloniaProperty.Register<PrimaryButton, IBrush?>(nameof(HoverBackground), Brushes.Transparent);

        public static readonly StyledProperty<IBrush?> PressedBackgroundProperty =
            AvaloniaProperty.Register<PrimaryButton, IBrush?>(nameof(PressedBackground), Brushes.Transparent);

        public static readonly StyledProperty<IBrush?> DisabledForegroundProperty =
            AvaloniaProperty.Register<PrimaryButton, IBrush?>(nameof(DisabledForeground), Brushes.Gray);

        static PrimaryButton()
        {
            // TemplatedControl already has CornerRadius, so only the default changes.
            CornerRadiusProperty.OverrideDefaultValue<PrimaryButton>(new CornerRadius(8));
        }

        public IBrush? HoverBackground
        {
            get => GetValue(HoverBackgroundProperty);
            set => SetValue(HoverBackgroundProperty, value);
        }

        public IBrush? PressedBackground
        {
            get => GetValue(PressedBackgroundProperty);
            set => SetValue(PressedBackgroundProperty, value);
        }

        public IBrush? DisabledForeground
        {
            get => GetValue(DisabledForegroundProperty);
            set => SetValue(DisabledForegroundProperty, value);
        }
    }
}
