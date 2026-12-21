using Avalonia;
using Avalonia.Controls;
using Avalonia.Data;
using Avalonia.Interactivity;
using Avalonia.Media;

namespace Fetchly.Controls.CustomControls
{
    public partial class NumericStepperBox : UserControl
    {
        public static readonly StyledProperty<double> ValueProperty =
            AvaloniaProperty.Register<NumericStepperBox, double>(nameof(Value), 0d,
                defaultBindingMode: BindingMode.TwoWay, coerce: ClampValue);

        public static readonly StyledProperty<double> StepProperty =
            AvaloniaProperty.Register<NumericStepperBox, double>(nameof(Step), 1d);

        public static readonly StyledProperty<double> MinimumProperty =
            AvaloniaProperty.Register<NumericStepperBox, double>(nameof(Minimum), double.MinValue);

        public static readonly StyledProperty<double> MaximumProperty =
            AvaloniaProperty.Register<NumericStepperBox, double>(nameof(Maximum), double.MaxValue);

        public static readonly StyledProperty<string> PlaceholderProperty =
            AvaloniaProperty.Register<NumericStepperBox, string>(nameof(Placeholder), string.Empty);

        public static readonly StyledProperty<bool> HasErrorProperty =
            AvaloniaProperty.Register<NumericStepperBox, bool>(nameof(HasError), false);

        public static readonly StyledProperty<string> ErrorTextProperty =
            AvaloniaProperty.Register<NumericStepperBox, string>(nameof(ErrorText), string.Empty);

        public static readonly StyledProperty<IBrush?> BackgroundColorProperty =
            AvaloniaProperty.Register<NumericStepperBox, IBrush?>(nameof(BackgroundColor));

        public static readonly StyledProperty<IBrush?> ForegroundColorProperty =
            AvaloniaProperty.Register<NumericStepperBox, IBrush?>(nameof(ForegroundColor));

        public static readonly StyledProperty<IBrush?> BorderColorProperty =
            AvaloniaProperty.Register<NumericStepperBox, IBrush?>(nameof(BorderColor));

        // Read-only (private setter) properties
        private bool _canIncrease = true;
        public static readonly DirectProperty<NumericStepperBox, bool> CanIncreaseProperty =
            AvaloniaProperty.RegisterDirect<NumericStepperBox, bool>(nameof(CanIncrease), o => o.CanIncrease);

        private bool _canDecrease = true;
        public static readonly DirectProperty<NumericStepperBox, bool> CanDecreaseProperty =
            AvaloniaProperty.RegisterDirect<NumericStepperBox, bool>(nameof(CanDecrease), o => o.CanDecrease);

        public double Value { get => GetValue(ValueProperty); set => SetValue(ValueProperty, value); }
        public double Step { get => GetValue(StepProperty); set => SetValue(StepProperty, value); }
        public double Minimum { get => GetValue(MinimumProperty); set => SetValue(MinimumProperty, value); }
        public double Maximum { get => GetValue(MaximumProperty); set => SetValue(MaximumProperty, value); }
        public string Placeholder { get => GetValue(PlaceholderProperty); set => SetValue(PlaceholderProperty, value); }
        public bool HasError { get => GetValue(HasErrorProperty); set => SetValue(HasErrorProperty, value); }
        public string ErrorText { get => GetValue(ErrorTextProperty); set => SetValue(ErrorTextProperty, value); }
        public IBrush? BackgroundColor { get => GetValue(BackgroundColorProperty); set => SetValue(BackgroundColorProperty, value); }
        public IBrush? ForegroundColor { get => GetValue(ForegroundColorProperty); set => SetValue(ForegroundColorProperty, value); }
        public IBrush? BorderColor { get => GetValue(BorderColorProperty); set => SetValue(BorderColorProperty, value); }

        public bool CanIncrease
        {
            get => _canIncrease;
            private set => SetAndRaise(CanIncreaseProperty, ref _canIncrease, value);
        }

        public bool CanDecrease
        {
            get => _canDecrease;
            private set => SetAndRaise(CanDecreaseProperty, ref _canDecrease, value);
        }

        static NumericStepperBox()
        {
            ValueProperty.Changed.AddClassHandler<NumericStepperBox>((c, _) => c.UpdateCanIncreaseDecrease());
            MinimumProperty.Changed.AddClassHandler<NumericStepperBox>((c, _) => c.OnMinMaxChanged());
            MaximumProperty.Changed.AddClassHandler<NumericStepperBox>((c, _) => c.OnMinMaxChanged());
        }

        public NumericStepperBox()
        {
            InitializeComponent();
            UpdateCanIncreaseDecrease();
        }

        private static double ClampValue(AvaloniaObject d, double value)
        {
            var control = (NumericStepperBox)d;
            if (value < control.Minimum) value = control.Minimum;
            if (value > control.Maximum) value = control.Maximum;
            return value;
        }

        private void OnMinMaxChanged()
        {
            CoerceValue(ValueProperty);   // re-clamp Value if the bounds tightened
            UpdateCanIncreaseDecrease();
        }

        private void UpdateCanIncreaseDecrease()
        {
            CanIncrease = Value < Maximum;
            CanDecrease = Value > Minimum;
        }

        private void IncreaseButton_Click(object? sender, RoutedEventArgs e) => Value += Step;

        private void DecreaseButton_Click(object? sender, RoutedEventArgs e) => Value -= Step;
    }
}
