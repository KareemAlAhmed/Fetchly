using Avalonia;
using Avalonia.Controls;
using Avalonia.Controls.Documents;
using Avalonia.Media;
using System;

namespace Fetchly.Controls
{
    /// <summary>
    /// A line icon drawn on a 24×24 grid and scaled to the control's size. Its colour is the
    /// inherited text colour, so an icon inside a button follows the button's Foreground and the theme.
    /// </summary>
    public sealed class StrokeIcon : Control
    {
        public static readonly StyledProperty<Geometry?> DataProperty =
            AvaloniaProperty.Register<StrokeIcon, Geometry?>(nameof(Data));

        public static readonly StyledProperty<IBrush?> ForegroundProperty =
            TextElement.ForegroundProperty.AddOwner<StrokeIcon>();

        /// <summary>Line width in 24-grid units (2 at 24 px; scaled with the icon).</summary>
        public static readonly StyledProperty<double> ThicknessProperty =
            AvaloniaProperty.Register<StrokeIcon, double>(nameof(Thickness), 2);

        public Geometry? Data { get => GetValue(DataProperty); set => SetValue(DataProperty, value); }
        public IBrush? Foreground { get => GetValue(ForegroundProperty); set => SetValue(ForegroundProperty, value); }
        public double Thickness { get => GetValue(ThicknessProperty); set => SetValue(ThicknessProperty, value); }

        static StrokeIcon()
        {
            AffectsRender<StrokeIcon>(DataProperty, ForegroundProperty, ThicknessProperty);
            WidthProperty.OverrideDefaultValue<StrokeIcon>(16);
            HeightProperty.OverrideDefaultValue<StrokeIcon>(16);
        }

        public override void Render(DrawingContext ctx)
        {
            if (Data is null || Foreground is null) return;
            double s = Math.Min(Bounds.Width, Bounds.Height) / 24.0;
            if (s <= 0) return;
            var pen = new Pen(Foreground, Thickness, lineCap: PenLineCap.Round, lineJoin: PenLineJoin.Round);
            using (ctx.PushTransform(Matrix.CreateScale(s, s)))
                ctx.DrawGeometry(null, pen, Data);
        }
    }

    /// <summary>The app's line icons (24×24 grid), for StrokeIcon.Data.</summary>
    public static class Icons
    {
        public static readonly Geometry Video = Geometry.Parse("M3 6h12v12H3z M15 10l6-3v10l-6-3z");
        public static readonly Geometry Audio = Geometry.Parse("M9 18V5l11-2v13 M6 15a3 3 0 1 0 0 6a3 3 0 1 0 0-6z M17 13a3 3 0 1 0 0 6a3 3 0 1 0 0-6z");
        public static readonly Geometry Image = Geometry.Parse("M3 5h18v14H3z M3 16l5-5 4 4 3-3 6 6 M15 9h0.01");
        public static readonly Geometry File = Geometry.Parse("M6 3h8l4 4v14H6z M14 3v4h4");
        public static readonly Geometry Link = Geometry.Parse("M10 14a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-1 1 M14 10a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l1-1");
        public static readonly Geometry Download = Geometry.Parse("M12 3v12 M7 10l5 5 5-5 M5 20h14");
        public static readonly Geometry Sun = Geometry.Parse("M12 8a4 4 0 1 0 0 8a4 4 0 1 0 0-8z M12 2v2 M12 20v2 M4.9 4.9l1.4 1.4 M17.7 17.7l1.4 1.4 M2 12h2 M20 12h2 M4.9 19.1l1.4-1.4 M17.7 6.3l1.4-1.4");
        public static readonly Geometry Moon = Geometry.Parse("M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z");
        public static readonly Geometry Trash = Geometry.Parse("M4 7h16 M9 7V4h6v3 M6 7l1 13h10l1-13");
        public static readonly Geometry Folder = Geometry.Parse("M3 6h6l2 2h10v11H3z");
        public static readonly Geometry Settings = Geometry.Parse("M4 6h9 M17 6h3 M15 4v4 M4 12h3 M11 12h9 M9 10v4 M4 18h11 M19 18h1 M17 16v4");
        public static readonly Geometry Pause = Geometry.Parse("M8 5v14 M16 5v14");
        public static readonly Geometry Play = Geometry.Parse("M7 4l13 8-13 8z");
        public static readonly Geometry Stop = Geometry.Parse("M6 6l12 12 M18 6L6 18");
        public static readonly Geometry Open = Geometry.Parse("M14 4h6v6 M20 4l-9 9 M18 14v6H4V6h6");
        public static readonly Geometry Archive = Geometry.Parse("M12 3l8 4v10l-8 4l-8-4V7z M4 7l8 4l8-4 M12 11v10");
        public static readonly Geometry Check = Geometry.Parse("M5 13l4 4L19 7");
        public static readonly Geometry Shield = Geometry.Parse("M12 3l7 3v6c0 4.5-3 7.5-7 9c-4-1.5-7-4.5-7-9V6z M9 12l2 2l4-4");
        public static readonly Geometry Copy = Geometry.Parse("M9 9h10v10H9z M5 15V5h10");
        public static readonly Geometry Plus = Geometry.Parse("M12 5v14 M5 12h14");
        public static readonly Geometry ChevronDown = Geometry.Parse("M6 9l6 6 6-6");
        public static readonly Geometry ChevronUp = Geometry.Parse("M6 15l6-6 6 6");
        public static readonly Geometry ToTop = Geometry.Parse("M6 4h12 M6 17l6-6 6 6");
        public static readonly Geometry ToBottom = Geometry.Parse("M6 20h12 M6 7l6 6 6-6");
        public static readonly Geometry Program = Geometry.Parse("M3 5h18v14H3z M3 9h18 M6 7h.01 M9 7h.01 M9 13l-2 2 2 2 M15 13l2 2-2 2");
        public static readonly Geometry Drive = Geometry.Parse("M3 7h18v10H3z M7 13h.01 M11 13h6");

        public static Geometry ForKind(string kind) => kind switch
        {
            "video" => Video,
            "audio" => Audio,
            "image" => Image,
            "archive" => Archive,
            "program" => Program,
            _ => File,
        };
    }
}
