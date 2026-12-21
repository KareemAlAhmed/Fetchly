using Avalonia;
using Avalonia.Controls;
using Avalonia.Media;
using System;
using System.Collections.Generic;
using System.Collections.Specialized;
using System.Linq;
using System.Text;

namespace Fetchly.Controls.CustomControls
{
    public class Sparkline : Control
    {
        public static readonly StyledProperty<IEnumerable<double>?> ValuesProperty =
            AvaloniaProperty.Register<Sparkline, IEnumerable<double>?>(nameof(Values));

        public static readonly StyledProperty<IBrush?> StrokeProperty =
            AvaloniaProperty.Register<Sparkline, IBrush?>(nameof(Stroke), Brushes.MediumPurple);

        public static readonly StyledProperty<double> StrokeThicknessProperty =
            AvaloniaProperty.Register<Sparkline, double>(nameof(StrokeThickness), 2);

        /// <summary>Fixed top of the scale. 0 = auto (highest value, minimum 1).</summary>
        public static readonly StyledProperty<double> MaxValueProperty =
            AvaloniaProperty.Register<Sparkline, double>(nameof(MaxValue), 0);

        public IEnumerable<double>? Values { get => GetValue(ValuesProperty); set => SetValue(ValuesProperty, value); }
        public IBrush? Stroke { get => GetValue(StrokeProperty); set => SetValue(StrokeProperty, value); }
        public double StrokeThickness { get => GetValue(StrokeThicknessProperty); set => SetValue(StrokeThicknessProperty, value); }
        public double MaxValue { get => GetValue(MaxValueProperty); set => SetValue(MaxValueProperty, value); }

        private INotifyCollectionChanged? _source;

        static Sparkline()
        {
            AffectsRender<Sparkline>(ValuesProperty, StrokeProperty, StrokeThicknessProperty, MaxValueProperty);
        }

        protected override void OnPropertyChanged(AvaloniaPropertyChangedEventArgs change)
        {
            base.OnPropertyChanged(change);
            if (change.Property != ValuesProperty) return;

            if (_source != null) _source.CollectionChanged -= OnSourceChanged;
            _source = change.NewValue as INotifyCollectionChanged;
            if (_source != null) _source.CollectionChanged += OnSourceChanged;
        }

        private void OnSourceChanged(object? sender, NotifyCollectionChangedEventArgs e) => InvalidateVisual();

        public override void Render(DrawingContext context)
        {
            var values = Values?.ToList();
            if (values is null || values.Count < 2 || Stroke is null) return;

            double w = Bounds.Width, h = Bounds.Height;
            double pad = StrokeThickness / 2;
            double max = MaxValue > 0 ? MaxValue : Math.Max(values.Max(), 1);

            var geometry = new StreamGeometry();
            using (var g = geometry.Open())
            {
                for (int i = 0; i < values.Count; i++)
                {
                    double x = i * w / (values.Count - 1);
                    double y = pad + (h - 2 * pad) * (1 - Math.Clamp(values[i] / max, 0, 1));
                    if (i == 0) g.BeginFigure(new Point(x, y), false);
                    else g.LineTo(new Point(x, y));
                }
                g.EndFigure(false);
            }

            var pen = new Pen(Stroke, StrokeThickness, lineCap: PenLineCap.Round, lineJoin: PenLineJoin.Round);
            context.DrawGeometry(null, pen, geometry);
        }
    }
}
