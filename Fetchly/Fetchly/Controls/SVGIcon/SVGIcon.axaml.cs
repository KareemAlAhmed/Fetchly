using Avalonia;
using Avalonia.Controls;
using Avalonia.Media;
using Avalonia.Media.Imaging;
using Avalonia.Svg.Skia;
using System;

namespace Fetchly.Controls
{
    public partial class SVGIcon : UserControl
    {
        public static readonly StyledProperty<Uri?> SourceProperty =
            AvaloniaProperty.Register<SVGIcon, Uri?>(nameof(Source));

        public static readonly StyledProperty<IBrush?> ColorProperty =
            AvaloniaProperty.Register<SVGIcon, IBrush?>(nameof(Color), Brushes.Black);

        public static readonly StyledProperty<double> SizeProperty =
            AvaloniaProperty.Register<SVGIcon, double>(nameof(Size), 16.0);

        public Uri? Source { get => GetValue(SourceProperty); set => SetValue(SourceProperty, value); }
        public IBrush? Color { get => GetValue(ColorProperty); set => SetValue(ColorProperty, value); }
        public double Size { get => GetValue(SizeProperty); set => SetValue(SizeProperty, value); }

        static SVGIcon()
        {
            SourceProperty.Changed.AddClassHandler<SVGIcon>((i, _) => i.UpdateMask());
            SizeProperty.Changed.AddClassHandler<SVGIcon>((i, _) => i.UpdateMask());
        }

        public SVGIcon()
        {
            InitializeComponent();
            UpdateMask();
        }

        private void UpdateMask()
        {
            if (Source is null)
            {
                IconRect.OpacityMask = null;
                return;
            }

            SvgSource? svgSource;
            try
            {
                // Source must be absolute, e.g. avares://Browsely/Assets/Icons/folder.svg
                svgSource = SvgSource.Load(Source.ToString(), null);
            }
            catch (Exception ex)
            {
                System.Diagnostics.Debug.WriteLine($"SVGIcon: failed to load {Source}: {ex.Message}");
                IconRect.OpacityMask = null;
                return;
            }

            double s = Size;

            var image = new Image
            {
                Source = new SvgImage { Source = svgSource },
                Width = s,
                Height = s,
                Stretch = Stretch.Uniform
            };

            // Not in the visual tree, so lay it out manually
            image.Measure(new Size(s, s));
            image.Arrange(new Rect(0, 0, s, s));

            IconRect.OpacityMask = new VisualBrush
            {
                Visual = image,
                Stretch = Stretch.Uniform
            };
        }
    }
}