using Avalonia;
using Avalonia.Controls;
using Avalonia.Data;
using Avalonia.Input;
using Avalonia.Interactivity;
using Avalonia.Media;
using Avalonia.Media.Immutable;
using System;
using System.Collections.ObjectModel;
using System.ComponentModel;
using System.Globalization;

namespace Fetchly.Controls.CustomControls
{
    public class DayCell : INotifyPropertyChanged
    {
        private static readonly IBrush AccentBg = new ImmutableSolidColorBrush(Color.FromRgb(0x3D, 0x6F, 0xFF));
        private static readonly IBrush TextPrimary = new ImmutableSolidColorBrush(Color.FromRgb(0xF2, 0xF2, 0xF2));
        private static readonly IBrush TextDim = new ImmutableSolidColorBrush(Color.FromRgb(0x6B, 0x6B, 0x6B));
        private static readonly IBrush TodayBorder = new ImmutableSolidColorBrush(Color.FromRgb(0x5A, 0x5A, 0x5A));
        private static readonly IBrush Transparent = Brushes.Transparent;

        public DateTime Date { get; set; }
        public string Day => Date.Day.ToString();
        public bool IsCurrentMonth { get; set; }
        public bool IsToday { get; set; }

        private bool _isSelected;
        public bool IsSelected
        {
            get => _isSelected;
            set { _isSelected = value; Raise(nameof(IsSelected)); RaiseVisuals(); }
        }

        // Bindable visual properties consumed by the day button template
        public IBrush CellBackground => IsSelected ? AccentBg : Transparent;
        public IBrush CellForeground => IsSelected ? Brushes.White
                                        : IsCurrentMonth ? TextPrimary
                                        : TextDim;
        public IBrush CellBorder => (!IsSelected && IsToday) ? TodayBorder : Transparent;
        public Thickness CellBorderThickness => (!IsSelected && IsToday) ? new Thickness(1) : new Thickness(0);

        private void RaiseVisuals()
        {
            Raise(nameof(CellBackground));
            Raise(nameof(CellForeground));
            Raise(nameof(CellBorder));
            Raise(nameof(CellBorderThickness));
        }

        public event PropertyChangedEventHandler? PropertyChanged;
        private void Raise(string name) => PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(name));
    }

    public partial class DatePicker : UserControl
    {
        public static readonly StyledProperty<DateTime?> SelectedDateProperty =
            AvaloniaProperty.Register<DatePicker, DateTime?>(nameof(SelectedDate),
                defaultBindingMode: BindingMode.TwoWay);

        public DateTime? SelectedDate
        {
            get => GetValue(SelectedDateProperty);
            set => SetValue(SelectedDateProperty, value);
        }

        /// <summary>Format used for the closed-state display text.</summary>
        public string DateDisplayFormat { get; set; } = "yyyy.MM.dd";

        public event EventHandler<DateTime?>? DateSelected;

        private DateTime _displayedMonth;
        private readonly ObservableCollection<DayCell> _cells = new();

        static DatePicker()
        {
            SelectedDateProperty.Changed.AddClassHandler<DatePicker>((p, e) => p.OnSelectedDateChanged(e));
        }

        public DatePicker()
        {
            InitializeComponent();
            DaysItemsControl.ItemsSource = _cells;
            _displayedMonth = new DateTime(DateTime.Today.Year, DateTime.Today.Month, 1);
            BuildCalendar();
        }

        private void OnSelectedDateChanged(AvaloniaPropertyChangedEventArgs e)
        {
            var value = e.NewValue as DateTime?;
            DisplayText.Text = value.HasValue
                ? value.Value.ToString(DateDisplayFormat, CultureInfo.InvariantCulture)
                : "Select date";

            if (value.HasValue)
                _displayedMonth = new DateTime(value.Value.Year, value.Value.Month, 1);

            BuildCalendar();
        }

        // Press (not release) toggles. With light-dismiss, a press outside the popup closes it
        // and is swallowed, so clicking the box while open just closes it instead of reopening.
        // The icon Button handles its own press, so this never double-toggles.
        private void InputBorder_PointerPressed(object? sender, PointerPressedEventArgs e)
        {
            if (e.GetCurrentPoint(this).Properties.IsLeftButtonPressed)
                TogglePopup();
        }

        private void CalendarIcon_Click(object? sender, RoutedEventArgs e) => TogglePopup();

        private void TogglePopup() => CalendarPopup.IsOpen = !CalendarPopup.IsOpen;

        private void PrevMonth_Click(object? sender, RoutedEventArgs e)
        {
            _displayedMonth = _displayedMonth.AddMonths(-1);
            BuildCalendar();
        }

        private void NextMonth_Click(object? sender, RoutedEventArgs e)
        {
            _displayedMonth = _displayedMonth.AddMonths(1);
            BuildCalendar();
        }

        private void DayButton_Click(object? sender, RoutedEventArgs e)
        {
            if (sender is Control { Tag: DayCell cell } && cell.IsCurrentMonth)
            {
                SelectedDate = cell.Date;
                DateSelected?.Invoke(this, cell.Date);
                CalendarPopup.IsOpen = false;
            }
        }

        /// <summary>
        /// Rebuilds the 6x7 grid for the displayed month, padding with grayed-out days from the
        /// previous/next month, Sunday-first (Su Mo Tu We Th Fr Sa).
        /// </summary>
        private void BuildCalendar()
        {
            MonthYearText.Text = _displayedMonth.ToString("yyyy.MM", CultureInfo.InvariantCulture);

            _cells.Clear();

            var firstOfMonth = _displayedMonth;
            int leadingDays = (int)firstOfMonth.DayOfWeek; // Sunday = 0
            var gridStart = firstOfMonth.AddDays(-leadingDays);

            // Always render 6 full weeks (42 cells) for a stable layout.
            for (int i = 0; i < 42; i++)
            {
                var date = gridStart.AddDays(i);
                _cells.Add(new DayCell
                {
                    Date = date,
                    IsCurrentMonth = date.Month == firstOfMonth.Month && date.Year == firstOfMonth.Year,
                    IsToday = date.Date == DateTime.Today,
                    IsSelected = SelectedDate.HasValue && date.Date == SelectedDate.Value.Date
                });
            }
        }
    }
}
