using System;
using System.Security.Cryptography;

namespace Fetchly.Settings
{
    public static partial class AppSettings
    {
        // The code that pairs Fetchly with the browser extension (see the engine's
        // server/bridge.go). A secret: kept with DPAPI like the proxy password, and
        // handed to the engine in its environment, never on its command line.
        private const string PairingKey = "BrowserPairing";

        // ── Fetchly's own updates ──

        private const string AppAutoUpdateKey = "AppAutoUpdate", AppUpdateLastCheckKey = "AppUpdateLastCheck";

        /// <summary>Whether Fetchly looks for a newer version once a day and downloads it (on by default).</summary>
        public static bool LoadAppAutoUpdate() => LoadValue(AppAutoUpdateKey) != "false";
        public static void SaveAppAutoUpdate(bool on) => Save(AppAutoUpdateKey, on ? "true" : "false");

        public static DateTime? LoadAppUpdateLastCheck() =>
            DateTime.TryParse(LoadValue(AppUpdateLastCheckKey), System.Globalization.CultureInfo.InvariantCulture,
                System.Globalization.DateTimeStyles.RoundtripKind, out var t) ? t : null;
        public static void SaveAppUpdateLastCheck(DateTime utc) => Save(AppUpdateLastCheckKey, utc.ToString("o", System.Globalization.CultureInfo.InvariantCulture));

        /// <summary>The pairing code, or "" when not paired.</summary>
        public static string LoadPairingCode() => Unprotect(LoadValue(PairingKey) ?? "");

        public static void SavePairingCode(string code) => Save(PairingKey, Protect(code));

        /// <summary>A fresh code: 16 random bytes in base32, in groups of five ("ABCDE-FGHIJ-…").</summary>
        public static string NewPairingCode()
        {
            const string alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
            var bytes = RandomNumberGenerator.GetBytes(16);
            var chars = new System.Text.StringBuilder();
            int buffer = 0, bits = 0;
            foreach (var b in bytes)
            {
                buffer = (buffer << 8) | b;
                bits += 8;
                while (bits >= 5)
                {
                    chars.Append(alphabet[(buffer >> (bits - 5)) & 31]);
                    bits -= 5;
                }
            }
            if (bits > 0) chars.Append(alphabet[(buffer << (5 - bits)) & 31]);
            var s = chars.ToString(); // 26 characters
            var groups = new System.Collections.Generic.List<string>();
            for (int i = 0; i < s.Length; i += 5) groups.Add(s.Substring(i, Math.Min(5, s.Length - i)));
            return string.Join("-", groups);
        }
    }
}
