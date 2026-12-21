using Fetchly.Services;
using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text;
using System.Text.Json;
using System.Threading.Tasks;

namespace Fetchly.Settings
{
    public static partial class AppSettings
    {
        private const string ThemeKey = "Theme";
        private const string LanguageKey = "Language";
        private static readonly string SettingsPath = Path.Combine(
            Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData),
            "Fetchly",
            "settings.json");

        // ── Shared read/write helpers ──────────────────────────────────────

        private static Dictionary<string, string> LoadAll()
        {
            try
            {
                if (File.Exists(SettingsPath))
                {
                    var json = File.ReadAllText(SettingsPath);
                    var settings = JsonSerializer.Deserialize<Dictionary<string, string>>(json);
                    if (settings != null)
                        return settings;
                }
            }
            catch { }

            return new Dictionary<string, string>();
        }

        private static void SaveAll(Dictionary<string, string> settings)
        {
            try
            {
                var directory = Path.GetDirectoryName(SettingsPath);
                if (!string.IsNullOrEmpty(directory) && !Directory.Exists(directory))
                    Directory.CreateDirectory(directory);

                var json = JsonSerializer.Serialize(settings);
                File.WriteAllText(SettingsPath, json);
            }
            catch { }
        }

        // ── Downloads at once ───────────────────────────────────────────────

        private const string MaxActiveKey = "MaxActive";
        public const int DefaultMaxActive = 3;
        public const int MaxActiveLimit = 16;   // the engine accepts 1-16

        /// <summary>How many downloads run at the same time; the rest wait in the queue.</summary>
        public static int LoadMaxActive()
        {
            var settings = LoadAll();
            if (settings.TryGetValue(MaxActiveKey, out var v) && int.TryParse(v, out var n) && n >= 1 && n <= MaxActiveLimit)
                return n;
            return DefaultMaxActive;
        }

        public static void SaveMaxActive(int n)
        {
            Save(MaxActiveKey, Math.Clamp(n, 1, MaxActiveLimit).ToString(System.Globalization.CultureInfo.InvariantCulture));
        }

        // ── Connections per download ────────────────────────────────────────

        private const string ConnectionsKey = "Connections";
        public const int DefaultConnections = 8;
        public const int ConnectionsLimit = 16;   // the engine accepts 1-16

        /// <summary>How many connections one download opens to the server. More fill a fast line and ride over a slow server.</summary>
        public static int LoadConnections()
        {
            var settings = LoadAll();
            if (settings.TryGetValue(ConnectionsKey, out var v) && int.TryParse(v, out var n) && n >= 1 && n <= ConnectionsLimit)
                return n;
            return DefaultConnections;
        }

        public static void SaveConnections(int n)
        {
            Save(ConnectionsKey, Math.Clamp(n, 1, ConnectionsLimit).ToString(System.Globalization.CultureInfo.InvariantCulture));
        }

        // ── Download folder ─────────────────────────────────────────────────

        private const string DownloadFolderKey = "DownloadFolder";

        /// <summary>Where downloads go when nothing else was chosen: Downloads\Fetchly.</summary>
        public static string DefaultDownloadFolder => Path.Combine(
            Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), "Downloads", "Fetchly");

        /// <summary>The folder new downloads are saved in (created when the first one starts).</summary>
        public static string LoadDownloadFolder()
        {
            var settings = LoadAll();
            if (settings.TryGetValue(DownloadFolderKey, out var dir) && !string.IsNullOrWhiteSpace(dir) && Path.IsPathFullyQualified(dir))
                return dir;
            return DefaultDownloadFolder;
        }

        public static void SaveDownloadFolder(string dir)
        {
            Save(DownloadFolderKey, dir);
        }

        // ── yt-dlp updates ──────────────────────────────────────────────────

        private const string YtDlpAutoUpdateKey = "YtDlpAutoUpdate";
        private const string YtDlpLastCheckKey = "YtDlpLastCheck";
        private const string YtDlpBundledStampKey = "YtDlpBundledStamp";

        /// <summary>Whether yt-dlp updates itself (checked once a day). On unless turned off.</summary>
        public static bool LoadYtDlpAutoUpdate()
            => !LoadAll().TryGetValue(YtDlpAutoUpdateKey, out var v) || v != "false";

        public static void SaveYtDlpAutoUpdate(bool on) => Save(YtDlpAutoUpdateKey, on ? "true" : "false");

        /// <summary>When yt-dlp was last checked for an update (UTC), or null for never.</summary>
        public static DateTime? LoadYtDlpLastCheck()
            => LoadAll().TryGetValue(YtDlpLastCheckKey, out var v) &&
               DateTime.TryParse(v, System.Globalization.CultureInfo.InvariantCulture,
                   System.Globalization.DateTimeStyles.RoundtripKind, out var t) ? t : null;

        public static void SaveYtDlpLastCheck(DateTime utc)
            => Save(YtDlpLastCheckKey, utc.ToString("o", System.Globalization.CultureInfo.InvariantCulture));

        /// <summary>Identifies the yt-dlp shipped with the app (size and date) when it was last copied out.</summary>
        public static string? LoadYtDlpBundledStamp() => LoadAll().TryGetValue(YtDlpBundledStampKey, out var v) ? v : null;
        public static void SaveYtDlpBundledStamp(string stamp) => Save(YtDlpBundledStampKey, stamp);

        private static readonly object Gate = new();

        /// <summary>Sets one key and keeps the others. Locked: settings are saved from more than one thread.</summary>
        private static void Save(string key, string value)
        {
            lock (Gate)
            {
                var settings = LoadAll();
                settings[key] = value;
                SaveAll(settings);
            }
        }

        /// <summary>A stored value by key (null when unset), for settings kept elsewhere (categories).</summary>
        public static string? LoadValue(string key) => LoadAll().TryGetValue(key, out var v) ? v : null;

        public static void SaveValue(string key, string value) => Save(key, value);

        // ── Recent folders (New download's "Save to") ───────────────────────

        private const string RecentFoldersKey = "RecentFolders";
        private const int RecentFoldersMax = 8;

        public static List<string> LoadRecentFolders()
        {
            try
            {
                if (LoadValue(RecentFoldersKey) is { } json)
                    return (JsonSerializer.Deserialize<List<string>>(json) ?? new())
                        .Where(d => !string.IsNullOrWhiteSpace(d) && Path.IsPathFullyQualified(d)).ToList();
            }
            catch (JsonException) { }
            return new List<string>();
        }

        /// <summary>Puts dir first in the recent folders (once).</summary>
        public static void AddRecentFolder(string dir)
        {
            if (!Path.IsPathFullyQualified(dir)) return;
            var list = LoadRecentFolders();
            list.RemoveAll(d => string.Equals(d.TrimEnd('\\'), dir.TrimEnd('\\'), StringComparison.OrdinalIgnoreCase));
            list.Insert(0, dir);
            Save(RecentFoldersKey, JsonSerializer.Serialize(list.Take(RecentFoldersMax).ToList()));
        }

        // ── Progress and complete windows ───────────────────────────────────

        private const string ShowProgressKey = "ShowProgressWindow";
        private const string ShowCompleteKey = "ShowCompleteDialog";

        /// <summary>Whether a download's progress window opens when it starts. On unless turned off.</summary>
        public static bool LoadShowProgress() => LoadValue(ShowProgressKey) != "false";
        public static void SaveShowProgress(bool on) => Save(ShowProgressKey, on ? "true" : "false");

        /// <summary>Whether "Download complete" is shown when a download finishes. On unless turned off.</summary>
        public static bool LoadShowComplete() => LoadValue(ShowCompleteKey) != "false";
        public static void SaveShowComplete(bool on) => Save(ShowCompleteKey, on ? "true" : "false");

        // ── Speed limit ─────────────────────────────────────────────────────

        private const string SpeedLimitKey = "SpeedLimitKB";
        public const int MinSpeedLimitKB = 8;   // the engine refuses less (connections would look stalled)

        /// <summary>The most KB/s all downloads together may use; 0 = no limit (the default).</summary>
        public static int LoadSpeedLimitKB()
        {
            var settings = LoadAll();
            if (settings.TryGetValue(SpeedLimitKey, out var v) && int.TryParse(v, out var n) && n >= MinSpeedLimitKB)
                return n;
            return 0;
        }

        public static void SaveSpeedLimitKB(int kb)
            => Save(SpeedLimitKey, (kb <= 0 ? 0 : Math.Max(kb, MinSpeedLimitKB)).ToString(System.Globalization.CultureInfo.InvariantCulture));

        // ── Clipboard ───────────────────────────────────────────────────────

        private const string WatchClipboardKey = "WatchClipboard";

        /// <summary>Whether a copied download link opens New download. On unless turned off.</summary>
        public static bool LoadWatchClipboard() => LoadValue(WatchClipboardKey) != "false";
        public static void SaveWatchClipboard(bool on) => Save(WatchClipboardKey, on ? "true" : "false");

        // ── A file of that name already there ────────────────────────────────

        private const string OnExistsKey = "OnExists";

        /// <summary>What a new download does when its file name is taken: "rename" (add a number, the
        /// default), "overwrite" (replace the old file once the new one is complete) or "ask".</summary>
        public static string LoadOnExists() => LoadValue(OnExistsKey) is "overwrite" or "ask" ? LoadValue(OnExistsKey)! : "rename";
        public static void SaveOnExists(string mode) => Save(OnExistsKey, mode is "overwrite" or "ask" ? mode : "rename");

        // ── Main window ─────────────────────────────────────────────────────

        private const string WindowKey = "MainWindow";

        /// <summary>Where the main window was last: its normal (not maximized) place in screen pixels, its
        /// size in device-independent units, and whether it was maximized. Null the first time.</summary>
        public static (int X, int Y, double W, double H, bool Max)? LoadWindowPlace()
        {
            var p = (LoadValue(WindowKey) ?? "").Split(',');
            var inv = System.Globalization.CultureInfo.InvariantCulture;
            if (p.Length == 5 && int.TryParse(p[0], System.Globalization.NumberStyles.Integer, inv, out var x) && int.TryParse(p[1], System.Globalization.NumberStyles.Integer, inv, out var y)
                && double.TryParse(p[2], System.Globalization.NumberStyles.Float, inv, out var w) && double.TryParse(p[3], System.Globalization.NumberStyles.Float, inv, out var h) && w > 0 && h > 0)
                return (x, y, w, h, p[4] == "max");
            return null;
        }

        public static void SaveWindowPlace(int x, int y, double w, double h, bool max)
            => Save(WindowKey, string.Join(',', x.ToString(System.Globalization.CultureInfo.InvariantCulture), y.ToString(System.Globalization.CultureInfo.InvariantCulture),
                   Math.Round(w).ToString(System.Globalization.CultureInfo.InvariantCulture), Math.Round(h).ToString(System.Globalization.CultureInfo.InvariantCulture), max ? "max" : "normal"));

        // ── Subtitles ───────────────────────────────────────────────────────

        private const string SubtitleLangKey = "SubtitleLang";

        /// <summary>The subtitle language last chosen in New download ("en"), or "" for none.</summary>
        public static string LoadSubtitleLang() => LoadValue(SubtitleLangKey) ?? "";
        public static void SaveSubtitleLang(string lang) => Save(SubtitleLangKey, lang);

        // ── Schedule ────────────────────────────────────────────────────────

        private const string ScheduleKey = "Schedule";

        /// <summary>When the scheduler starts and stops the queue; off unless turned on.</summary>
        public static Fetchly.Services.Schedule LoadSchedule()
        {
            try
            {
                if (LoadValue(ScheduleKey) is { } json && JsonSerializer.Deserialize<Fetchly.Services.Schedule>(json) is { } s)
                    return s;
            }
            catch { }
            return new Fetchly.Services.Schedule();
        }

        public static void SaveSchedule(Fetchly.Services.Schedule s) => Save(ScheduleKey, JsonSerializer.Serialize(s));

        // ── Browser logins ──────────────────────────────────────────────────

        private const string BrowserLoginsKey = "BrowserLogins";

        /// <summary>Whether the browser's cookies sent with a page are used for videos that need a login. On unless turned off.</summary>
        public static bool LoadBrowserLogins() => LoadValue(BrowserLoginsKey) != "false";
        public static void SaveBrowserLogins(bool on) => Save(BrowserLoginsKey, on ? "true" : "false");

        // ── Theme ───────────────────────────────────────────────────────────

        public static AppTheme LoadTheme()
        {
            var settings = LoadAll();
            if (settings.TryGetValue(ThemeKey, out var themeValue) && Enum.TryParse(themeValue, out AppTheme theme))
                return theme;

            return AppTheme.System;
        }

        public static void SaveTheme(AppTheme theme)
        {
            Save(ThemeKey, theme.ToString());
        }

        // ── Language ────────────────────────────────────────────────────────

        //public static AppLanguage LoadLanguage()
        //{
        //    var settings = LoadAll();
        //    if (settings.TryGetValue(LanguageKey, out var languageValue) && Enum.TryParse(languageValue, out AppLanguage language))
        //        return language;

        //    return AppLanguage.English;
        //}

        //public static void SaveLanguage(AppLanguage language)
        //{
        //    var settings = LoadAll();              // read what's already there (e.g. Theme)
        //    settings[LanguageKey] = language.ToString(); // update just this key
        //    SaveAll(settings);                     // write everything back, merged
        //}
    }
}
