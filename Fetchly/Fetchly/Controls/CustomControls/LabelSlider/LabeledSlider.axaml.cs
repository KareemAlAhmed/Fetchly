using Avalonia;
using Avalonia.Controls;
using Avalonia.Data;
using Avalonia.Media;
using System;
using System.Globalization;

namespace Fetchly.Controls.CustomControls
{
    public partial class LabeledSlider : UserControl
    {
        private static StyledProperty<T> Reg<T>(string name, T def, bool twoWay = false) =>
            AvaloniaProperty.Register<LabeledSlider, T>(name, def,
                defaultBindingMode: twoWay ? BindingMode.TwoWay : BindingMode.OneWay);

        public static readonly StyledProperty<double> ValueProperty = Reg("Value", 0.0, twoWay: true);
        public static readonly StyledProperty<double> MinimumProperty = Reg("Minimum", 0.0);
        public static readonly StyledProperty<double> MaximumProperty = Reg("Maximum", 100.0);
        public static readonly StyledProperty<double> StepProperty = Reg("Step", 1.0);
        public static readonly StyledProperty<string> ValueFormatProperty = Reg("ValueFormat", "{0:0}%");
        public static readonly StyledProperty<double> TextWidthProperty = Reg("TextWidth", 44.0);
        public static readonly StyledProperty<IBrush?> AccentBrushProperty = Reg<IBrush?>("AccentBrush", null);
        public static readonly StyledProperty<IBrush?> TrackBrushProperty = Reg<IBrush?>("TrackBrush", null);
        public static readonly StyledProperty<IBrush?> TextBrushProperty = Reg<IBrush?>("TextBrush", null);

        public double Value { get => GetValue(ValueProperty); set => SetValue(ValueProperty, value); }
        public double Minimum { get => GetValue(MinimumProperty); set => SetValue(MinimumProperty, value); }
        public double Maximum { get => GetValue(MaximumProperty); set => SetValue(MaximumProperty, value); }
        public double Step { get => GetValue(StepProperty); set => SetValue(StepProperty, value); }
        public string ValueFormat { get => GetValue(ValueFormatProperty); set => SetValue(ValueFormatProperty, value); }
        public double TextWidth { get => GetValue(TextWidthProperty); set => SetValue(TextWidthProperty, value); }
        public IBrush? AccentBrush { get => GetValue(AccentBrushProperty); set => SetValue(AccentBrushProperty, value); }
        public IBrush? TrackBrush { get => GetValue(TrackBrushProperty); set => SetValue(TrackBrushProperty, value); }
        public IBrush? TextBrush { get => GetValue(TextBrushProperty); set => SetValue(TextBrushProperty, value); }

        static LabeledSlider()
        {
            ValueProperty.Changed.AddClassHandler<LabeledSlider>((c, _) => c.UpdateText());
            ValueFormatProperty.Changed.AddClassHandler<LabeledSlider>((c, _) => c.UpdateText());
        }

        public LabeledSlider()
        {
            InitializeComponent();

            // Theme defaults (follow theme switches); any value set in XAML replaces these bindings.
            this.Bind(AccentBrushProperty, this.GetResourceObservable("Accent_Brush_1"));
            this.Bind(TrackBrushProperty, this.GetResourceObservable("Background_Brush_3"));
            this.Bind(TextBrushProperty, this.GetResourceObservable("Disabled_Text_Brush_1"));

            UpdateText();
        }

        private void UpdateText()
        {
            if (ValueLabel is null) return;
            try { ValueLabel.Text = string.Format(CultureInfo.CurrentCulture, ValueFormat, Value); }
            catch (FormatException) { ValueLabel.Text = Value.ToString("0"); }  // bad format string
        }
    }
}
