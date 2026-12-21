using System;
using System.Threading.Tasks;
using Avalonia;
using Avalonia.Animation;
using Avalonia.Controls;
using Avalonia.Controls.ApplicationLifetimes;
using Avalonia.Platform;
using Avalonia.Styling;
using Avalonia.Threading;
using Fetchly.Settings;

namespace Fetchly.Services
{
    public enum AppTheme
    {
        Light,
        Dark,
        System
    }

    public class ThemeManager : IDisposable
    {
        private static readonly TimeSpan FadeDuration = TimeSpan.FromMilliseconds(120);

        public AppTheme Current { get; private set; } = AppTheme.System;

        // Raised when the effective theme actually changes (user choice or OS change)
        public event EventHandler? ThemeChanged;

        public ThemeManager()
        {
            if (Application.Current is { } app)
                app.ActualThemeVariantChanged += OnActualThemeVariantChanged;

            // Load saved theme. At startup there is usually no window yet, so no fade.
            SetTheme(AppSettings.LoadTheme());
        }

        public void SetTheme(AppTheme theme)
        {
            Current = theme;
            AppSettings.SaveTheme(theme);

            // Run on the UI thread; the animation path needs it
            if (Dispatcher.UIThread.CheckAccess())
                _ = ApplyThemeWithAnimationAsync(theme);
            else
                Dispatcher.UIThread.Post(() => _ = ApplyThemeWithAnimationAsync(theme));
        }

        // Fires for both our own changes and OS light/dark changes (when Current == System)
        private void OnActualThemeVariantChanged(object? sender, EventArgs e)
            => ThemeChanged?.Invoke(this, EventArgs.Empty);

        public AppTheme DetectSystemTheme()
        {
            var scheme = Application.Current?.PlatformSettings?.GetColorValues().ThemeVariant;
            return scheme == PlatformThemeVariant.Dark ? AppTheme.Dark : AppTheme.Light;
        }

        public AppTheme GetEffectiveTheme()
            => Current == AppTheme.System ? DetectSystemTheme() : Current;

        private static ThemeVariant ToVariant(AppTheme theme) => theme switch
        {
            AppTheme.Light => ThemeVariant.Light,
            AppTheme.Dark => ThemeVariant.Dark,
            _ => ThemeVariant.Default   // follows the OS automatically
        };

        private static Window? GetMainWindow()
            => (Application.Current?.ApplicationLifetime as IClassicDesktopStyleApplicationLifetime)?.MainWindow;

        private async Task ApplyThemeWithAnimationAsync(AppTheme theme)
        {
            var app = Application.Current;
            if (app == null) return;

            var variant = ToVariant(theme);
            var window = GetMainWindow();

            // No window yet (startup) or not visible: just apply
            if (window == null || !window.IsVisible)
            {
                app.RequestedThemeVariant = variant;
                return;
            }

            await FadeAsync(window, 1, 0);
            window.Opacity = 0;                 // hold at 0 so it doesn't flash back to 1
            app.RequestedThemeVariant = variant;
            await FadeAsync(window, 0, 1);
            window.Opacity = 1;
        }

        private static Task FadeAsync(Window window, double from, double to)
        {
            var animation = new Animation
            {
                Duration = FadeDuration,
                Children =
                {
                    new KeyFrame { Cue = new Cue(0d), Setters = { new Setter(Visual.OpacityProperty, from) } },
                    new KeyFrame { Cue = new Cue(1d), Setters = { new Setter(Visual.OpacityProperty, to) } }
                }
            };
            return animation.RunAsync(window);
        }

        public void Dispose()
        {
            if (Application.Current is { } app)
                app.ActualThemeVariantChanged -= OnActualThemeVariantChanged;
        }
    }
}