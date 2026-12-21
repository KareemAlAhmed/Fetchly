using Avalonia;
using Avalonia.Controls;
using Avalonia.Data;
using Avalonia.Media;
using System;

namespace Fetchly.Controls.CustomControls
{
    public partial class CheckBoxV1 : UserControl
    {
        public static readonly StyledProperty<string?> TextProperty =
            AvaloniaProperty.Register<CheckBoxV1, string?>(nameof(Text), string.Empty);

        public static readonly StyledProperty<bool?> IsCheckedProperty =
            AvaloniaProperty.Register<CheckBoxV1, bool?>(nameof(IsChecked), false,
                defaultBindingMode: BindingMode.TwoWay);

        public static readonly StyledProperty<IBrush?> ContentColorProperty =
            AvaloniaProperty.Register<CheckBoxV1, IBrush?>(nameof(ContentColor), Brushes.White);

        public static readonly StyledProperty<double> ContentFontSizeProperty =
            AvaloniaProperty.Register<CheckBoxV1, double>(nameof(ContentFontSize), 13.0);

        public string? Text { get => GetValue(TextProperty); set => SetValue(TextProperty, value); }
        public bool? IsChecked { get => GetValue(IsCheckedProperty); set => SetValue(IsCheckedProperty, value); }
        public IBrush? ContentColor { get => GetValue(ContentColorProperty); set => SetValue(ContentColorProperty, value); }
        public double ContentFontSize { get => GetValue(ContentFontSizeProperty); set => SetValue(ContentFontSizeProperty, value); }

        /// <summary>Raised with the new value whenever IsChecked changes.</summary>
        public event EventHandler<bool?>? CheckedChanged;

        static CheckBoxV1()
        {
            IsCheckedProperty.Changed.AddClassHandler<CheckBoxV1>(
                (c, e) => c.CheckedChanged?.Invoke(c, e.NewValue as bool?));
        }

        public CheckBoxV1()
        {
            InitializeComponent();
        }
    }
}
