using Avalonia;
using Avalonia.Controls;
using Avalonia.Data;
using System.Collections;

namespace Fetchly.Controls.CustomControls
{
    /// <summary>
    /// Wrapper around Avalonia's ComboBox. CornerRadius / BorderBrush / BorderThickness
    /// are inherited from UserControl, so they are no longer redefined here.
    /// </summary>
    public partial class ComboBox : UserControl
    {
        public static readonly StyledProperty<IEnumerable?> ItemsSourceProperty =
            AvaloniaProperty.Register<ComboBox, IEnumerable?>(nameof(ItemsSource));

        public static readonly StyledProperty<object?> SelectedItemProperty =
            AvaloniaProperty.Register<ComboBox, object?>(nameof(SelectedItem),
                defaultBindingMode: BindingMode.TwoWay);

        public static readonly StyledProperty<string> TextProperty =
            AvaloniaProperty.Register<ComboBox, string>(nameof(Text), string.Empty,
                defaultBindingMode: BindingMode.TwoWay);

        /// <summary>Property name shown for each item (Avalonia has no DisplayMemberPath, so it becomes DisplayMemberBinding).</summary>
        public static readonly StyledProperty<string> DisplayMemberPathProperty =
            AvaloniaProperty.Register<ComboBox, string>(nameof(DisplayMemberPath), string.Empty);

        public static readonly StyledProperty<bool> IsTextEditableProperty =
            AvaloniaProperty.Register<ComboBox, bool>(nameof(IsTextEditable), true);

        public static readonly StyledProperty<bool> IsOnlyNumericProperty =
            AvaloniaProperty.Register<ComboBox, bool>(nameof(IsOnlyNumeric), false);

        public IEnumerable? ItemsSource { get => GetValue(ItemsSourceProperty); set => SetValue(ItemsSourceProperty, value); }
        public object? SelectedItem { get => GetValue(SelectedItemProperty); set => SetValue(SelectedItemProperty, value); }
        public string Text { get => GetValue(TextProperty); set => SetValue(TextProperty, value); }
        public string DisplayMemberPath { get => GetValue(DisplayMemberPathProperty); set => SetValue(DisplayMemberPathProperty, value); }
        public bool IsTextEditable { get => GetValue(IsTextEditableProperty); set => SetValue(IsTextEditableProperty, value); }
        public bool IsOnlyNumeric { get => GetValue(IsOnlyNumericProperty); set => SetValue(IsOnlyNumericProperty, value); }

        static ComboBox()
        {
            DisplayMemberPathProperty.Changed.AddClassHandler<ComboBox>((c, _) => c.ApplyDisplayMember());
        }

        public ComboBox()
        {
            InitializeComponent();
            ApplyDisplayMember();
        }

        private void ApplyDisplayMember()
        {
            PART_ComboBox.DisplayMemberBinding =
                string.IsNullOrWhiteSpace(DisplayMemberPath) ? null : new Binding(DisplayMemberPath);
        }
    }
}
