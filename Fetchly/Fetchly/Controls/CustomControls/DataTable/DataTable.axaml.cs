using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Presenters;
using Avalonia.Controls.Templates;
using Avalonia.Data;
using Avalonia.Layout;
using Avalonia.Styling;
using Fetchly.Controls.CustomControls;
using System;
using System.Collections;
using System.Collections.ObjectModel;
using System.Collections.Specialized;
using System.ComponentModel;
using System.Windows.Input;

namespace Fetchly.Controls.CustomControls
{
    public class RowContext
    {
        public object Item { get; set; } = default!;
        public DataTable Table { get; set; } = default!;
    }

    public partial class DataTable : UserControl
    {
        private readonly ObservableCollection<RowContext> _wrappedItems = new();
        private INotifyCollectionChanged? _sourceNotify;

        // ── Styled properties ─────────────────────────────────

        public static readonly StyledProperty<ObservableCollection<TableColumn>> ColumnsProperty =
            AvaloniaProperty.Register<DataTable, ObservableCollection<TableColumn>>(nameof(Columns));

        public static readonly StyledProperty<ObservableCollection<TableAction>> ActionsProperty =
            AvaloniaProperty.Register<DataTable, ObservableCollection<TableAction>>(nameof(Actions));

        public static readonly StyledProperty<IEnumerable?> ItemsSourceProperty =
            AvaloniaProperty.Register<DataTable, IEnumerable?>(nameof(ItemsSource));

        public static readonly StyledProperty<bool> CanAddRowProperty =
            AvaloniaProperty.Register<DataTable, bool>(nameof(CanAddRow), false);

        public static readonly StyledProperty<IDataTemplate?> AddRowTemplateProperty =
            AvaloniaProperty.Register<DataTable, IDataTemplate?>(nameof(AddRowTemplate));

        public static readonly StyledProperty<IDataTemplate?> RowTemplateProperty =
            AvaloniaProperty.Register<DataTable, IDataTemplate?>(nameof(RowTemplate));

        public static readonly StyledProperty<ICommand?> AddRowConfirmCommandProperty =
            AvaloniaProperty.Register<DataTable, ICommand?>(nameof(AddRowConfirmCommand));

        public static readonly StyledProperty<ICommand?> AddRowCancelCommandProperty =
            AvaloniaProperty.Register<DataTable, ICommand?>(nameof(AddRowCancelCommand));

        public static readonly StyledProperty<bool> IsAddingRowProperty =
            AvaloniaProperty.Register<DataTable, bool>(nameof(IsAddingRow), false);

        public static readonly StyledProperty<IDataTemplate?> TriggerTemplateProperty =
            AvaloniaProperty.Register<DataTable, IDataTemplate?>(nameof(TriggerTemplate));

        public static readonly StyledProperty<ICommand?> EditCommandProperty =
            AvaloniaProperty.Register<DataTable, ICommand?>(nameof(EditCommand));

        public static readonly StyledProperty<ICommand?> DeleteCommandProperty =
            AvaloniaProperty.Register<DataTable, ICommand?>(nameof(DeleteCommand));

        public static readonly StyledProperty<IDataTemplate?> EditButtonTemplateProperty =
            AvaloniaProperty.Register<DataTable, IDataTemplate?>(nameof(EditButtonTemplate));

        public static readonly StyledProperty<IDataTemplate?> DeleteButtonTemplateProperty =
            AvaloniaProperty.Register<DataTable, IDataTemplate?>(nameof(DeleteButtonTemplate));

        public ObservableCollection<TableColumn> Columns { get => GetValue(ColumnsProperty); set => SetValue(ColumnsProperty, value); }
        public ObservableCollection<TableAction> Actions { get => GetValue(ActionsProperty); set => SetValue(ActionsProperty, value); }
        public IEnumerable? ItemsSource { get => GetValue(ItemsSourceProperty); set => SetValue(ItemsSourceProperty, value); }
        public bool CanAddRow { get => GetValue(CanAddRowProperty); set => SetValue(CanAddRowProperty, value); }
        public IDataTemplate? AddRowTemplate { get => GetValue(AddRowTemplateProperty); set => SetValue(AddRowTemplateProperty, value); }
        public IDataTemplate? RowTemplate { get => GetValue(RowTemplateProperty); set => SetValue(RowTemplateProperty, value); }
        public ICommand? AddRowConfirmCommand { get => GetValue(AddRowConfirmCommandProperty); set => SetValue(AddRowConfirmCommandProperty, value); }
        public ICommand? AddRowCancelCommand { get => GetValue(AddRowCancelCommandProperty); set => SetValue(AddRowCancelCommandProperty, value); }
        public bool IsAddingRow { get => GetValue(IsAddingRowProperty); set => SetValue(IsAddingRowProperty, value); }
        public IDataTemplate? TriggerTemplate { get => GetValue(TriggerTemplateProperty); set => SetValue(TriggerTemplateProperty, value); }
        public ICommand? EditCommand { get => GetValue(EditCommandProperty); set => SetValue(EditCommandProperty, value); }
        public ICommand? DeleteCommand { get => GetValue(DeleteCommandProperty); set => SetValue(DeleteCommandProperty, value); }
        public IDataTemplate? EditButtonTemplate { get => GetValue(EditButtonTemplateProperty); set => SetValue(EditButtonTemplateProperty, value); }
        public IDataTemplate? DeleteButtonTemplate { get => GetValue(DeleteButtonTemplateProperty); set => SetValue(DeleteButtonTemplateProperty, value); }

        static DataTable()
        {
            ActionsProperty.Changed.AddClassHandler<DataTable>((t, e) => t.OnCollectionPropertyChanged<TableAction>(e));
            ColumnsProperty.Changed.AddClassHandler<DataTable>((t, e) => t.OnCollectionPropertyChanged<TableColumn>(e));
            ItemsSourceProperty.Changed.AddClassHandler<DataTable>((t, e) => t.OnItemsSourceChanged(e));
            CanAddRowProperty.Changed.AddClassHandler<DataTable>((t, _) => t.RebuildIfLoaded());
            IsAddingRowProperty.Changed.AddClassHandler<DataTable>((t, _) => t.RebuildIfLoaded());
        }

        // ── Constructor ───────────────────────────────────────

        public DataTable()
        {
            InitializeComponent();
            Columns = new ObservableCollection<TableColumn>();
            Actions = new ObservableCollection<TableAction>();
            Loaded += (_, _) => Rebuild();
        }

        private void RebuildIfLoaded()
        {
            if (IsLoaded) Rebuild();
        }

        // Re-hooks CollectionChanged if the whole Columns / Actions collection is replaced.
        private void OnCollectionPropertyChanged<T>(AvaloniaPropertyChangedEventArgs e)
        {
            if (e.OldValue is INotifyCollectionChanged oldC) oldC.CollectionChanged -= OnColumnsOrActionsChanged;
            if (e.NewValue is INotifyCollectionChanged newC) newC.CollectionChanged += OnColumnsOrActionsChanged;
            RebuildIfLoaded();
        }

        private void OnColumnsOrActionsChanged(object? sender, NotifyCollectionChangedEventArgs e) => RebuildIfLoaded();

        // ── ItemsSource ───────────────────────────────────────

        private void OnItemsSourceChanged(AvaloniaPropertyChangedEventArgs e)
        {
            if (_sourceNotify != null)
            {
                _sourceNotify.CollectionChanged -= OnSourceCollectionChanged;
                _sourceNotify = null;
            }

            _wrappedItems.Clear();

            if (e.NewValue is IEnumerable items)
            {
                foreach (var item in items)
                    _wrappedItems.Add(new RowContext { Item = item, Table = this });

                if (items is INotifyCollectionChanged notify)
                {
                    _sourceNotify = notify;
                    notify.CollectionChanged += OnSourceCollectionChanged;
                }
            }

            RebuildIfLoaded();
        }

        private void OnSourceCollectionChanged(object? sender, NotifyCollectionChangedEventArgs args)
        {
            if (args.Action == NotifyCollectionChangedAction.Add && args.NewItems != null)
            {
                int index = args.NewStartingIndex >= 0 ? args.NewStartingIndex : _wrappedItems.Count;
                foreach (var item in args.NewItems)
                    _wrappedItems.Insert(index++, new RowContext { Item = item, Table = this });
            }
            else if (args.Action == NotifyCollectionChangedAction.Remove && args.OldStartingIndex >= 0)
            {
                _wrappedItems.RemoveAt(args.OldStartingIndex);
            }
            else
            {
                _wrappedItems.Clear();
                if (ItemsSource != null)
                    foreach (var item in ItemsSource)
                        _wrappedItems.Add(new RowContext { Item = item, Table = this });
            }

            RebuildIfLoaded();
        }

        // ── Rebuild — single shared Grid ──────────────────────

        private ControlTheme? ActionTheme => this.FindResource("ActionButtonStyle") as ControlTheme;

        private void Rebuild()
        {
            TableGrid.Children.Clear();
            TableGrid.ColumnDefinitions.Clear();
            TableGrid.RowDefinitions.Clear();

            // Left padding column
            TableGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(16) });

            // Data columns
            foreach (var col in Columns)
                TableGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = col.Width });

            // Actions column
            if (Actions?.Count > 0)
                TableGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

            // Right padding column
            TableGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(16) });

            // Header row
            TableGrid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            BuildHeader();

            // Data rows
            for (int r = 0; r < _wrappedItems.Count; r++)
            {
                TableGrid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
                BuildDataRow(_wrappedItems[r], r + 1);
            }

            // Add row
            if (CanAddRow)
            {
                int addRowIndex = _wrappedItems.Count + 1;
                TableGrid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
                BuildAddRow(addRowIndex);
            }
        }

        // ── Header row ────────────────────────────────────────

        private void BuildHeader()
        {
            var headerBg = new Border { BorderThickness = new Thickness(0, 0, 0, 1) };
            headerBg.Classes.Add("tableLine");
            Grid.SetRow(headerBg, 0);
            Grid.SetColumnSpan(headerBg, TotalColumnCount());
            TableGrid.Children.Add(headerBg);

            for (int i = 0; i < Columns.Count; i++)
            {
                var tb = new Avalonia.Controls.TextBlock
                {
                    Text = Columns[i].Header,
                    FontSize = 12,
                    VerticalAlignment = VerticalAlignment.Center,
                    Margin = new Thickness(0, 10, 0, 10)
                };
                tb.Classes.Add("tableHeader");
                Grid.SetRow(tb, 0);
                Grid.SetColumn(tb, i + 1);  // +1 for padding column
                TableGrid.Children.Add(tb);
            }
        }

        private void BuildDataRow(RowContext ctx, int rowIndex)
        {
            // Single border spanning all columns. Background, hover and cursor come from the
            // "tableRow" style, so no MouseEnter/MouseLeave handlers are needed.
            var rowBorder = new Border { BorderThickness = new Thickness(0, 0, 0, 1) };
            rowBorder.Classes.Add("tableRow");
            rowBorder.Classes.Add("tableLine");

            Grid.SetRow(rowBorder, rowIndex);
            Grid.SetColumn(rowBorder, 0);
            Grid.SetColumnSpan(rowBorder, TotalColumnCount());
            TableGrid.Children.Add(rowBorder);

            if (RowTemplate != null)
            {
                var cp = new ContentPresenter
                {
                    ContentTemplate = RowTemplate,
                    Content = ctx.Item,
                    VerticalAlignment = VerticalAlignment.Center,
                    Margin = new Thickness(0, 12, 0, 12)
                };
                Grid.SetRow(cp, rowIndex);
                Grid.SetColumn(cp, 1);
                Grid.SetColumnSpan(cp, TotalColumnCount() - 2);
                TableGrid.Children.Add(cp);
                return;
            }

            // Data cells: added AFTER the border so they render on top; IsHitTestVisible=false
            // lets pointer events pass through to rowBorder.
            for (int i = 0; i < Columns.Count; i++)
            {
                var col = Columns[i];
                Control cell;

                if (col.CellTemplate != null)
                {
                    cell = new ContentPresenter
                    {
                        ContentTemplate = col.CellTemplate,
                        Content = ctx.Item,
                        VerticalAlignment = VerticalAlignment.Center,
                        Margin = new Thickness(0, 12, 0, 12),
                        IsHitTestVisible = false
                    };
                }
                else
                {
                    var tb = new Avalonia.Controls.TextBlock
                    {
                        VerticalAlignment = VerticalAlignment.Center,
                        Margin = new Thickness(0, 12, 0, 12),
                        Text = GetNestedValue(ctx.Item, col.BindingPath)?.ToString() ?? string.Empty,
                        IsHitTestVisible = false
                    };
                    tb.Classes.Add("tableCell");

                    if (ctx.Item is INotifyPropertyChanged npc)
                    {
                        var path = col.BindingPath;
                        npc.PropertyChanged += (_, e) =>
                        {
                            if (e.PropertyName == null || path.StartsWith(e.PropertyName))
                                tb.Text = GetNestedValue(ctx.Item, path)?.ToString() ?? string.Empty;
                        };
                    }

                    cell = tb;
                }

                Grid.SetRow(cell, rowIndex);
                Grid.SetColumn(cell, i + 1);
                TableGrid.Children.Add(cell);
            }

            // Action buttons: these NEED hit testing, so IsHitTestVisible stays true
            if (Actions?.Count > 0)
            {
                var panel = new StackPanel
                {
                    Orientation = Orientation.Horizontal,
                    HorizontalAlignment = HorizontalAlignment.Right,
                    VerticalAlignment = VerticalAlignment.Center,
                    Margin = new Thickness(0, 12, 0, 12)
                };

                foreach (var action in Actions)
                {
                    var btn = new Button
                    {
                        Theme = ActionTheme,
                        Command = action.Command,
                        CommandParameter = action.CommandParameterSelector != null
                            ? action.CommandParameterSelector(ctx.Item)
                            : ctx.Item
                    };
                    ToolTip.SetTip(btn, action.Tooltip);

                    if (action.ButtonTemplate != null)
                    {
                        btn.ContentTemplate = action.ButtonTemplate;
                        btn.Content = ctx.Item;
                    }

                    panel.Children.Add(btn);
                }

                Grid.SetRow(panel, rowIndex);
                Grid.SetColumn(panel, Columns.Count + 1);
                TableGrid.Children.Add(panel);
            }
        }

        private void BuildAddRow(int rowIndex)
        {
            var addBorder = new Border { BorderThickness = new Thickness(0, 1, 0, 0) };
            addBorder.Classes.Add("tableLine");
            Grid.SetRow(addBorder, rowIndex);
            Grid.SetColumnSpan(addBorder, TotalColumnCount());
            TableGrid.Children.Add(addBorder);

            if (IsAddingRow && AddRowTemplate != null)
            {
                // ── Inline edit row ───────────────────────────────
                var presenter = new ContentPresenter { ContentTemplate = AddRowTemplate };
                presenter.Bind(ContentPresenter.ContentProperty,
                    new Binding(nameof(DataContext)) { Source = this });

                var confirmBtn = new Button
                {
                    Content = "✓",
                    Margin = new Thickness(4, 0, 0, 0),
                    Padding = new Thickness(8, 4, 8, 4),
                    Command = AddRowConfirmCommand,
                    Theme = ActionTheme
                };

                var cancelBtn = new Button
                {
                    Content = "✕",
                    Margin = new Thickness(4, 0, 0, 0),
                    Padding = new Thickness(8, 4, 8, 4),
                    Command = AddRowCancelCommand,
                    Theme = ActionTheme
                };

                // Wire cancel to also flip IsAddingRow back
                cancelBtn.Click += (_, _) => IsAddingRow = false;

                var actionPanel = new StackPanel
                {
                    Orientation = Orientation.Horizontal,
                    HorizontalAlignment = HorizontalAlignment.Right,
                    VerticalAlignment = VerticalAlignment.Center
                };
                actionPanel.Children.Add(confirmBtn);
                actionPanel.Children.Add(cancelBtn);

                // Template content spans the data columns
                Grid.SetRow(presenter, rowIndex);
                Grid.SetColumn(presenter, 1);
                Grid.SetColumnSpan(presenter, Columns.Count);
                TableGrid.Children.Add(presenter);

                if (Actions?.Count > 0)
                {
                    Grid.SetRow(actionPanel, rowIndex);
                    Grid.SetColumn(actionPanel, Columns.Count + 1);
                    TableGrid.Children.Add(actionPanel);
                }
                else
                {
                    // No actions column: append buttons after the last data column
                    Grid.SetRow(actionPanel, rowIndex);
                    Grid.SetColumn(actionPanel, Columns.Count);
                    Grid.SetColumnSpan(actionPanel, 1);
                    TableGrid.Children.Add(actionPanel);
                }
            }
            else
            {
                // ── Trigger button (default "+ add new" state) ────
                var btn = new Button
                {
                    HorizontalAlignment = HorizontalAlignment.Left,
                    Padding = new Thickness(8, 6, 8, 6),
                    Theme = ActionTheme
                };
                btn.Click += (_, _) => IsAddingRow = true;

                if (AddRowTemplate == null)
                {
                    btn.Content = "+ add new";
                }
                else
                {
                    btn.Margin = new Thickness(0, 5, 0, 5);

                    // Use TriggerTemplate if provided, else default label
                    if (TriggerTemplate != null)
                    {
                        btn.ContentTemplate = TriggerTemplate;
                        btn.Content = DataContext;
                    }
                    else
                    {
                        btn.Content = "+ add new";
                    }
                }

                Grid.SetRow(btn, rowIndex);
                Grid.SetColumn(btn, 1);
                Grid.SetColumnSpan(btn, TotalColumnCount() - 2);
                TableGrid.Children.Add(btn);
            }
        }

        // Includes both padding columns
        private int TotalColumnCount() =>
            1 + Columns.Count + (Actions?.Count > 0 ? 1 : 0) + 1;

        private static object? GetNestedValue(object item, string path)
        {
            var parts = path.Split('.');
            object? current = item;
            foreach (var part in parts)
            {
                if (current == null) return null;
                current = current.GetType().GetProperty(part)?.GetValue(current);
            }
            return current;
        }
    }
}
