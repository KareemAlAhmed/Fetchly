using Avalonia;
using Avalonia.Controls;
using Avalonia.Data;
using Avalonia.Layout;
using Avalonia.Media;

namespace Fetchly.Controls.CustomControls
{
    public partial class TextBox : UserControl
    {
        public static readonly StyledProperty<string> TextProperty =
            AvaloniaProperty.Register<TextBox, string>(nameof(Text), string.Empty,
                defaultBindingMode: BindingMode.TwoWay);

        public static readonly StyledProperty<bool> IsOnlyNumericProperty =
            AvaloniaProperty.Register<TextBox, bool>(nameof(IsOnlyNumeric), false);

        public static readonly StyledProperty<string?> PlaceholderProperty =
            AvaloniaProperty.Register<TextBox, string?>(nameof(Placeholder), string.Empty);

        public static readonly StyledProperty<bool> CanAcceptReturnProperty =
            AvaloniaProperty.Register<TextBox, bool>(nameof(CanAcceptReturn), false);

        // (spelling kept for compatibility with existing XAML)
        public static readonly StyledProperty<VerticalAlignment> TextVerticalAlignementProperty =
            AvaloniaProperty.Register<TextBox, VerticalAlignment>(nameof(TextVerticalAlignement), VerticalAlignment.Center);

        public static readonly StyledProperty<TextWrapping> TextWrappingProperty =
            AvaloniaProperty.Register<TextBox, TextWrapping>(nameof(TextWrapping), TextWrapping.NoWrap);

        public static readonly StyledProperty<bool> HasErrorProperty =
            AvaloniaProperty.Register<TextBox, bool>(nameof(HasError), false);

        public static readonly StyledProperty<string?> ErrorTextProperty =
            AvaloniaProperty.Register<TextBox, string?>(nameof(ErrorText), string.Empty);

        public static readonly StyledProperty<IBrush?> ForegroundColorProperty =
            AvaloniaProperty.Register<TextBox, IBrush?>(nameof(ForegroundColor));

        public static readonly StyledProperty<IBrush?> BackgroundColorProperty =
            AvaloniaProperty.Register<TextBox, IBrush?>(nameof(BackgroundColor));

        public static readonly StyledProperty<IBrush?> BorderColorProperty =
            AvaloniaProperty.Register<TextBox, IBrush?>(nameof(BorderColor));

        static TextBox()
        {
            // BorderThickness is inherited from UserControl; the WPF version defaulted it to 1.5.
            BorderThicknessProperty.OverrideDefaultValue<TextBox>(new Thickness(1.5));
        }

        public string Text { get => GetValue(TextProperty); set => SetValue(TextProperty, value); }
        public bool IsOnlyNumeric { get => GetValue(IsOnlyNumericProperty); set => SetValue(IsOnlyNumericProperty, value); }
        public string? Placeholder { get => GetValue(PlaceholderProperty); set => SetValue(PlaceholderProperty, value); }
        public bool CanAcceptReturn { get => GetValue(CanAcceptReturnProperty); set => SetValue(CanAcceptReturnProperty, value); }
        public VerticalAlignment TextVerticalAlignement { get => GetValue(TextVerticalAlignementProperty); set => SetValue(TextVerticalAlignementProperty, value); }
        public TextWrapping TextWrapping { get => GetValue(TextWrappingProperty); set => SetValue(TextWrappingProperty, value); }
        public bool HasError { get => GetValue(HasErrorProperty); set => SetValue(HasErrorProperty, value); }
        public string? ErrorText { get => GetValue(ErrorTextProperty); set => SetValue(ErrorTextProperty, value); }
        public IBrush? ForegroundColor { get => GetValue(ForegroundColorProperty); set => SetValue(ForegroundColorProperty, value); }
        public IBrush? BackgroundColor { get => GetValue(BackgroundColorProperty); set => SetValue(BackgroundColorProperty, value); }
        public IBrush? BorderColor { get => GetValue(BorderColorProperty); set => SetValue(BorderColorProperty, value); }

        public TextBox()
        {
            InitializeComponent();
        }
    }
}
