using Avalonia.Controls.Templates;
using CommunityToolkit.Mvvm.ComponentModel;
using System;

namespace Fetchly.Controls.CustomControls
{
    public partial class TabControlItem : ObservableObject
    {
        [ObservableProperty]
        private string _header = string.Empty;

        /// <summary>
        /// Absolute SVG URI, e.g. "avares://Browsely/Assets/Icons/home.svg"
        /// (the old pack://application:,,, form no longer exists in Avalonia).
        /// </summary>
        [ObservableProperty]
        [NotifyPropertyChangedFor(nameof(IconUri))]
        private string? _iconSource;

        [ObservableProperty]
        private object? _content;

        [ObservableProperty]
        private bool _isSelected;

        [ObservableProperty]
        private IDataTemplate? _contentTemplate;

        /// <summary>SVGIcon.Source takes a Uri, and a binding won't convert string → Uri, so the template binds to this.</summary>
        public Uri? IconUri =>
            string.IsNullOrWhiteSpace(IconSource) ? null : new Uri(IconSource, UriKind.RelativeOrAbsolute);
    }
}
