using System;
using System.Globalization;
using System.Net;
using System.Net.Http;
using System.Runtime.InteropServices;
using System.Text;

namespace Fetchly.Settings
{
    /// <summary>Which proxy downloads go through.</summary>
    public enum ProxyMode { System, None, Manual }

    /// <summary>The proxy as chosen in Settings. Type is "http" or "socks5".</summary>
    public sealed record ProxyChoice(ProxyMode Mode, string Type, string Host, int Port, string User, string Password)
    {
        public static readonly ProxyChoice Default = new(ProxyMode.System, "http", "", 0, "", "");

        /// <summary>What is wrong with a manual proxy, or null when it can be used.</summary>
        public string? Problem()
        {
            if (Mode != ProxyMode.Manual) return null;
            if (Type is not ("http" or "socks5")) return "Choose HTTP or SOCKS5.";
            var h = Host.Trim();
            if (h.Length == 0) return "Type the proxy's address, like 127.0.0.1 or proxy.example.com.";
            if (Uri.CheckHostName(h.Trim('[', ']')) == UriHostNameType.Unknown) return "That proxy address is not a host name or an IP address.";
            if (Port is < 1 or > 65535) return "The port is a number from 1 to 65535.";
            if (Password.Length > 0 && User.Trim().Length == 0) return "A password needs a user name.";
            return null;
        }
    }

    public static partial class AppSettings
    {
        private const string ProxyModeKey = "ProxyMode", ProxyTypeKey = "ProxyType", ProxyHostKey = "ProxyHost",
                             ProxyPortKey = "ProxyPort", ProxyUserKey = "ProxyUser", ProxyPasswordKey = "ProxyPassword";

        public static ProxyChoice LoadProxy()
        {
            var s = LoadAll();
            string Get(string k) => s.TryGetValue(k, out var v) ? v : "";
            var mode = Get(ProxyModeKey) switch { "none" => ProxyMode.None, "manual" => ProxyMode.Manual, _ => ProxyMode.System };
            int.TryParse(Get(ProxyPortKey), NumberStyles.None, CultureInfo.InvariantCulture, out var port);
            return new ProxyChoice(mode, Get(ProxyTypeKey) == "socks5" ? "socks5" : "http", Get(ProxyHostKey), port,
                                   Get(ProxyUserKey), Unprotect(Get(ProxyPasswordKey)));
        }

        public static void SaveProxy(ProxyChoice c)
        {
            lock (Gate)
            {
                var s = LoadAll();
                s[ProxyModeKey] = c.Mode switch { ProxyMode.None => "none", ProxyMode.Manual => "manual", _ => "system" };
                s[ProxyTypeKey] = c.Type;
                s[ProxyHostKey] = c.Host.Trim();
                s[ProxyPortKey] = c.Port > 0 ? c.Port.ToString(CultureInfo.InvariantCulture) : "";
                s[ProxyUserKey] = c.User.Trim();
                s[ProxyPasswordKey] = Protect(c.Password);
                SaveAll(s);
            }
        }

        /// <summary>
        /// The proxy address for the engine (scheme://user:password@host:port), "" for none.
        /// System: what Windows would use for a typical site (its proxy settings, including
        /// automatic configuration scripts), or none when that is not a proxy the engine can use.
        /// </summary>
        public static string EngineProxy(ProxyChoice c)
        {
            switch (c.Mode)
            {
                case ProxyMode.None:
                    return "";
                case ProxyMode.Manual:
                    if (c.Problem() != null) return "";
                    var host = c.Host.Trim();
                    if (host.Contains(':') && !host.StartsWith('[')) host = "[" + host + "]"; // IPv6
                    var login = c.User.Trim().Length == 0 ? ""
                        : Uri.EscapeDataString(c.User.Trim()) + (c.Password.Length > 0 ? ":" + Uri.EscapeDataString(c.Password) : "") + "@";
                    // socks5h: the proxy looks up the site's name, so the name never leaves through local DNS.
                    var scheme = c.Type == "socks5" ? "socks5h" : "http";
                    return $"{scheme}://{login}{host}:{c.Port.ToString(CultureInfo.InvariantCulture)}";
                default:
                    return SystemProxy() is { } u ? $"{u.Scheme}://{u.Authority}" : "";
            }
        }

        /// <summary>The proxy Windows uses for a typical site; null when it goes direct or uses a
        /// kind of proxy the engine cannot (SOCKS4 from the Windows settings).</summary>
        public static Uri? SystemProxy()
        {
            try
            {
                var site = new Uri("https://www.example.com/");
                var p = HttpClient.DefaultProxy;
                if (p.IsBypassed(site)) return null;
                var u = p.GetProxy(site);
                if (u == null || u == site || u.Host.Length == 0) return null;
                return u.Scheme is "http" or "https" ? u : null;
            }
            catch (Exception) { return null; }
        }

        /// <summary>For the app's own downloads (yt-dlp updates): the same proxy as the engine.</summary>
        public static HttpMessageHandler ProxyHandler()
        {
            var c = LoadProxy();
            var h = new SocketsHttpHandler();
            switch (c.Mode)
            {
                case ProxyMode.None:
                    h.UseProxy = false;
                    break;
                case ProxyMode.Manual when c.Problem() == null:
                    var host = c.Host.Trim();
                    if (host.Contains(':') && !host.StartsWith('[')) host = "[" + host + "]";
                    var p = new WebProxy(new Uri($"{c.Type}://{host}:{c.Port.ToString(CultureInfo.InvariantCulture)}")) { BypassProxyOnLocal = true };
                    if (c.User.Trim().Length > 0) p.Credentials = new NetworkCredential(c.User.Trim(), c.Password);
                    h.Proxy = p;
                    break;
                case ProxyMode.Manual:
                    h.UseProxy = false; // unusable: as the engine, none
                    break;
                // System: the default, Windows' settings.
            }
            return h;
        }

        // ── Password kept with Windows DPAPI: only this Windows user can read it ──

        private const string DpapiPrefix = "dpapi:";

        private static string Protect(string password)
        {
            if (password.Length == 0) return "";
            var data = Dpapi(Encoding.UTF8.GetBytes(password), protect: true);
            return data == null ? "" : DpapiPrefix + Convert.ToBase64String(data);
        }

        private static string Unprotect(string stored)
        {
            if (!stored.StartsWith(DpapiPrefix, StringComparison.Ordinal)) return "";
            try
            {
                var data = Dpapi(Convert.FromBase64String(stored[DpapiPrefix.Length..]), protect: false);
                return data == null ? "" : Encoding.UTF8.GetString(data);
            }
            catch (FormatException) { return ""; }
        }

        [StructLayout(LayoutKind.Sequential)]
        private struct DataBlob { public int Size; public IntPtr Data; }

        [DllImport("crypt32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
        private static extern bool CryptProtectData(ref DataBlob input, string? description, IntPtr entropy, IntPtr reserved, IntPtr prompt, int flags, ref DataBlob output);

        [DllImport("crypt32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
        private static extern bool CryptUnprotectData(ref DataBlob input, IntPtr description, IntPtr entropy, IntPtr reserved, IntPtr prompt, int flags, ref DataBlob output);

        [DllImport("kernel32.dll")]
        private static extern IntPtr LocalFree(IntPtr mem);

        private static byte[]? Dpapi(byte[] input, bool protect)
        {
            if (!OperatingSystem.IsWindows()) return null;
            var inBlob = new DataBlob { Size = input.Length, Data = Marshal.AllocHGlobal(input.Length) };
            var outBlob = new DataBlob();
            try
            {
                Marshal.Copy(input, 0, inBlob.Data, input.Length);
                const int UiForbidden = 1;
                var ok = protect
                    ? CryptProtectData(ref inBlob, "Fetchly proxy", IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, UiForbidden, ref outBlob)
                    : CryptUnprotectData(ref inBlob, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, UiForbidden, ref outBlob);
                if (!ok) return null;
                var result = new byte[outBlob.Size];
                Marshal.Copy(outBlob.Data, result, 0, outBlob.Size);
                return result;
            }
            finally
            {
                Marshal.FreeHGlobal(inBlob.Data);
                if (outBlob.Data != IntPtr.Zero) LocalFree(outBlob.Data);
            }
        }
    }
}
