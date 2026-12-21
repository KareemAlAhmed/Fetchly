using Avalonia;
using Avalonia.Media;

namespace Fetchly.Controls.CustomControls
{
    /// <summary>Template lives in Themes/CustomControls.axaml.</summary>
    public class RadioButton : Avalonia.Controls.RadioButton
    {
        public static readonly StyledProperty<IBrush?> OuterStrokeProperty =
            AvaloniaProperty.Register<RadioButton, IBrush?>(nameof(OuterStroke), Brush.Parse("#6B6B6E"));

        public static readonly StyledProperty<IBrush?> DotFillProperty =
            AvaloniaProperty.Register<RadioButton, IBrush?>(nameof(DotFill), Brush.Parse("#3D6BFF"));

        public static readonly StyledProperty<double> OuterSizeProperty =
            AvaloniaProperty.Register<RadioButton, double>(nameof(OuterSize), 18.0);

        public static readonly StyledProperty<double> DotSizeProperty =
            AvaloniaProperty.Register<RadioButton, double>(nameof(DotSize), 8.0);

        public IBrush? OuterStroke { get => GetValue(OuterStrokeProperty); set => SetValue(OuterStrokeProperty, value); }
        public IBrush? DotFill     { get => GetValue(DotFillProperty);     set => SetValue(DotFillProperty, value); }
        public double OuterSize    { get => GetValue(OuterSizeProperty);   set => SetValue(OuterSizeProperty, value); }
        public double DotSize      { get => GetValue(DotSizeProperty);     set => SetValue(DotSizeProperty, value); }
    }
}

//<customControls:RadioButton Content="None"
//    IsChecked="{Binding LabelFormat, Converter={StaticResource EnumToBoolConverter}, ConverterParameter=None}"
//    Margin="0,0,0,12"/>
