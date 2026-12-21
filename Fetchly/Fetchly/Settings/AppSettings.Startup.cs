using Microsoft.Win32;
using System;

namespace Fetchly.Settings
{
    public static partial class AppSettings
    {
        // ── Startup and the tray ──

        private const string CloseToTrayKey = "CloseToTray", StartWithWindowsKey = "StartWithWindows";

        /// <summary>Whether closing the main window hides it (Fetchly keeps running in the tray); on by default.</summary>
        public static bool LoadCloseToTray() => LoadValue(CloseToTrayKey) != "false";
        public static void SaveCloseToTray(bool on) => Save(CloseToTrayKey, on ? "true" : "false");

        /// <summary>Fetchly in Windows' list of programs started at sign-in (this user's Run key), started with
        /// --background: in the tray, no window. On by default, from the first start that knows about it.</summary>
        public static class Autostart
        {
            private const string RunKey = @"Software\Microsoft\Windows\CurrentVersion\Run";
            private const string ValueName = "Fetchly";

            /// <summary>The choice in Settings (what Windows does may differ when the user turned it off in Task Manager).</summary>
            public static bool Wanted => LoadValue(StartWithWindowsKey) != "false";

            /// <summary>Saves the choice and writes it to Windows; throws when the registry refuses.</summary>
            public static void Set(bool on)
            {
                Save(StartWithWindowsKey, on ? "true" : "false");
                Write(on);
            }

            /// <summary>At each start: the choice is written again, so the entry follows Fetchly if it moved.</summary>
            public static void Apply()
            {
                try { Write(Wanted); }
                catch (Exception ex) { System.Diagnostics.Debug.WriteLine("autostart: " + ex.Message); }
            }

            private static void Write(bool on)
            {
#if DEBUG
                // A development build never registers itself: it would replace the installed Fetchly's entry.
                _ = on;
#else
                if (!OperatingSystem.IsWindows()) return;
                using var k = Registry.CurrentUser.CreateSubKey(RunKey);
                if (on)
                {
                    var exe = Environment.ProcessPath ?? throw new InvalidOperationException("Fetchly's own path is unknown.");
                    var value = "\"" + exe + "\" --background";
                    if (k.GetValue(ValueName) as string != value) k.SetValue(ValueName, value);
                }
                else
                {
                    k.DeleteValue(ValueName, throwOnMissingValue: false);
                }
#endif
            }
        }
    }
}
