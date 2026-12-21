using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Templates;

namespace Fetchly.Controls.CustomControls
{
    public class TableColumn : AvaloniaObject
    {
        // Column header label
        public static readonly StyledProperty<string> HeaderProperty =
            AvaloniaProperty.Register<TableColumn, string>(nameof(Header), string.Empty);

        public string Header
        {
            get => GetValue(HeaderProperty);
            set => SetValue(HeaderProperty, value);
        }

        // Binding path on the data item  e.g. "Name", "Category.Name"
        public static readonly StyledProperty<string> BindingPathProperty =
            AvaloniaProperty.Register<TableColumn, string>(nameof(BindingPath), string.Empty);

        public string BindingPath
        {
            get => GetValue(BindingPathProperty);
            set => SetValue(BindingPathProperty, value);
        }

        // Optional custom cell template — if null, shows text via BindingPath
        public static readonly StyledProperty<IDataTemplate?> CellTemplateProperty =
            AvaloniaProperty.Register<TableColumn, IDataTemplate?>(nameof(CellTemplate));

        public IDataTemplate? CellTemplate
        {
            get => GetValue(CellTemplateProperty);
            set => SetValue(CellTemplateProperty, value);
        }

        // Column width e.g. "200", "*", "Auto"
        public static readonly StyledProperty<GridLength> WidthProperty =
            AvaloniaProperty.Register<TableColumn, GridLength>(nameof(Width), new GridLength(1, GridUnitType.Star));

        public GridLength Width
        {
            get => GetValue(WidthProperty);
            set => SetValue(WidthProperty, value);
        }
    }
}
