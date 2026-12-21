using Avalonia;
using Avalonia.Controls;
using Avalonia.Data.Converters;
using Avalonia.Media;
using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Text;
using System.Threading.Tasks;
using System.Windows; 

namespace Fetchly.Convertors
{
    public class BrushOrResourceFallbackConverter : IValueConverter
    {
        public object? Convert(object? value, Type targetType, object? parameter, CultureInfo culture)
        {
            if (value is IBrush b) return b;

            if (parameter is string key &&
                Application.Current is { } app &&
                app.TryGetResource(key, app.ActualThemeVariant, out var resource) &&
                resource is IBrush fallback)
            {
                return fallback;
            }

            return AvaloniaProperty.UnsetValue;
        }

        public object? ConvertBack(object? value, Type targetType, object? parameter, CultureInfo culture)
            => throw new NotSupportedException();
    }
}
