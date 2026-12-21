using Avalonia.Input.Platform;
using Avalonia.Threading;
using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.InteropServices;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    /// <summary>
    /// Watches the clipboard for a copied download link, as XDM does. Windows counts every
    /// clipboard change (GetClipboardSequenceNumber), so the watcher only compares that number
    /// twice a second and reads the text when it changed. What was on the clipboard when
    /// watching began is not offered, nor the same link twice in a row.
    /// </summary>
    public sealed class ClipboardWatcher : IDisposable
    {
        [DllImport("user32.dll")]
        private static extern uint GetClipboardSequenceNumber();

        private readonly Func<IClipboard?> _clipboard;
        private readonly DispatcherTimer _timer;
        private uint _seq;
        private string? _last;
        private bool _reading;

        /// <summary>A download link was copied (raised on the UI thread).</summary>
        public event Action<string>? LinkCopied;

        /// <summary>When false, changes are noted but nothing is offered.</summary>
        public bool Enabled { get; set; }

        public ClipboardWatcher(Func<IClipboard?> clipboard)
        {
            _clipboard = clipboard;
            _timer = new DispatcherTimer(TimeSpan.FromMilliseconds(500), DispatcherPriority.Background, (_, _) => _ = Tick());
        }

        public void Start()
        {
            if (!OperatingSystem.IsWindows()) return;
            _seq = GetClipboardSequenceNumber();
            _timer.Start();
        }

        public void Dispose() => _timer.Stop();

        private async Task Tick()
        {
            if (_reading) return;
            var seq = GetClipboardSequenceNumber();
            if (seq == _seq) return;
            _seq = seq;
            if (!Enabled || _clipboard() is not { } clipboard) return;
            _reading = true;
            try
            {
                var text = (await clipboard.TryGetTextAsync())?.Trim();
                if (text == null || text == _last || !IsDownloadLink(text)) return;
                _last = text;
                LinkCopied?.Invoke(text);
            }
            catch (Exception) { /* another program holds the clipboard; the next change is read */ }
            finally { _reading = false; }
        }

        /// <summary>File types a copied link is offered for: video, music, archives, programs, books.</summary>
        private static readonly HashSet<string> FileExts = new(StringComparer.OrdinalIgnoreCase)
        {
            ".mp4", ".mkv", ".webm", ".avi", ".mov", ".flv", ".wmv", ".m4v", ".3gp", ".ts", ".m3u8", ".mpd",
            ".mp3", ".m4a", ".aac", ".wav", ".flac", ".ogg", ".opus", ".wma",
            ".zip", ".rar", ".7z", ".tar", ".gz", ".tgz", ".bz2", ".xz",
            ".exe", ".msi", ".apk", ".iso", ".dmg", ".deb", ".rpm",
            ".pdf", ".epub",
        };

        /// <summary>
        /// Whether text is one link worth offering: a link to a file of a type above, or to a video
        /// page of a site whose videos are usually downloaded. Ordinary page links are not offered:
        /// copying links is common, and a dialog for each would be in the way.
        /// </summary>
        public static bool IsDownloadLink(string text)
        {
            if (text.Length > 2048 || text.AsSpan().IndexOfAny(" \t\r\n") >= 0) return false;
            if (!Uri.TryCreate(text, UriKind.Absolute, out var u) || (u.Scheme != Uri.UriSchemeHttp && u.Scheme != Uri.UriSchemeHttps))
                return false;
            if (FileExts.Contains(Path.GetExtension(u.AbsolutePath))) return true;

            var host = u.Host.ToLowerInvariant();
            foreach (var prefix in new[] { "www.", "m.", "music.", "mobile." })
                if (host.StartsWith(prefix, StringComparison.Ordinal)) { host = host[prefix.Length..]; break; }
            var path = u.AbsolutePath.ToLowerInvariant();
            var parts = path.Split('/', StringSplitOptions.RemoveEmptyEntries);
            return host switch
            {
                "youtube.com" => (path == "/watch" && u.Query.Contains("v=")) || path.StartsWith("/shorts/") || path.StartsWith("/live/"),
                "youtu.be" => parts.Length == 1,
                "vimeo.com" => parts.Length >= 1 && long.TryParse(parts[^1], out _),
                "dailymotion.com" => path.StartsWith("/video/"),
                "dai.ly" => parts.Length == 1,
                "tiktok.com" => path.Contains("/video/"),
                "instagram.com" => path.StartsWith("/reel/") || path.StartsWith("/reels/") || path.StartsWith("/p/") || path.StartsWith("/tv/"),
                "x.com" or "twitter.com" => path.Contains("/status/"),
                "facebook.com" => path.StartsWith("/watch") || path.Contains("/videos/") || path.StartsWith("/reel/"),
                "fb.watch" => parts.Length == 1,
                "twitch.tv" => path.StartsWith("/videos/") || path.Contains("/clip/"),
                "soundcloud.com" => parts.Length == 2,
                _ => false,
            };
        }
    }
}
