using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Primitives;
using Avalonia.Interactivity;
using CommunityToolkit.Mvvm.Input;
using System;
using System.Collections.ObjectModel;

namespace Fetchly.Controls.CustomControls
{
    public partial class TabControl : UserControl
    {
        // ── Tabs ──────────────────────────────────────────────
        public static readonly StyledProperty<ObservableCollection<TabControlItem>> TabsProperty =
            AvaloniaProperty.Register<TabControl, ObservableCollection<TabControlItem>>(nameof(Tabs));

        public ObservableCollection<TabControlItem> Tabs
        {
            get => GetValue(TabsProperty);
            set => SetValue(TabsProperty, value);
        }

        // ── SelectedTab ───────────────────────────────────────
        public static readonly StyledProperty<TabControlItem?> SelectedTabProperty =
            AvaloniaProperty.Register<TabControl, TabControlItem?>(nameof(SelectedTab));

        public TabControlItem? SelectedTab
        {
            get => GetValue(SelectedTabProperty);
            set => SetValue(SelectedTabProperty, value);
        }

        // ── IsVertical (default: true) ────────────────────────
        public static readonly StyledProperty<bool> IsVerticalProperty =
            AvaloniaProperty.Register<TabControl, bool>(nameof(IsVertical), true);

        public bool IsVertical
        {
            get => GetValue(IsVerticalProperty);
            set => SetValue(IsVerticalProperty, value);
        }

        // ── TabStripWidth ─────────────────────────────────────
        public static readonly StyledProperty<GridLength> TabStripWidthProperty =
            AvaloniaProperty.Register<TabControl, GridLength>(nameof(TabStripWidth), new GridLength(160));

        public GridLength TabStripWidth
        {
            get => GetValue(TabStripWidthProperty);
            set => SetValue(TabStripWidthProperty, value);
        }

        // ── DefaultSelectedIndex (0 = first tab) ──────────────
        public static readonly StyledProperty<int> DefaultSelectedIndexProperty =
            AvaloniaProperty.Register<TabControl, int>(nameof(DefaultSelectedIndex), 0);

        public int DefaultSelectedIndex
        {
            get => GetValue(DefaultSelectedIndexProperty);
            set => SetValue(DefaultSelectedIndexProperty, value);
        }

        // ── Command ───────────────────────────────────────────
        public IRelayCommand<TabControlItem> SelectTabCommand { get; }

        public TabControl()
        {
            InitializeComponent();
            Tabs = new ObservableCollection<TabControlItem>();

            SelectTabCommand = new RelayCommand<TabControlItem>(tab =>
            {
                if (Tabs is null || tab is null) return;

                foreach (var t in Tabs)
                    t.IsSelected = false;

                tab.IsSelected = true;
                SelectedTab = tab;
            });

            // Default selection runs after all XAML properties are set.
            Loaded += OnLoaded;
        }

        private void OnLoaded(object? sender, RoutedEventArgs e)
        {
            if (Tabs is null || Tabs.Count == 0) return;

            var index = Math.Clamp(DefaultSelectedIndex, 0, Tabs.Count - 1);
            SelectTabCommand.Execute(Tabs[index]);
        }
    }
}
