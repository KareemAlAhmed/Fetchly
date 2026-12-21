using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    /// <summary>A newer Fetchly, as the signed feed describes it.</summary>
    public sealed record AppUpdate(Version Version, string File, long Size, string Sha256, Version MinFrom, string Notes, Uri Url)
    {
        public string VersionText => Version.ToString(3);
    }

    /// <summary>
    /// Fetchly's own updates. A feed (latest.json, next to the release files on GitHub) says which
    /// version is newest, with its update's size and SHA-256. The feed is signed (ECDSA P-256, made
    /// by installer\tools\signfeed with keys\update-signing-key.pem, which never ships) and checked
    /// here with the public key: a changed feed is refused, and an update whose bytes do not match
    /// the feed is never run. An older or equal version is ignored, so an old feed cannot downgrade.
    ///
    /// The update is the same Fetchly-Update-x.exe a user would run by hand, run silently
    /// (/VERYSILENT) with /RELAUNCH=1 so it starts Fetchly again when it is done.
    /// </summary>
    public static class AppUpdater
    {
        /// <summary>Where the feed is: the newest release of github.com/KareemAlAhmed/Fetchly (which must be public:
        /// installed copies fetch it without signing in). Each release carries latest.json and the update it names.</summary>
        public const string DefaultFeed = "https://github.com/KareemAlAhmed/Fetchly/releases/latest/download/latest.json";

        // keys\update-signing-key.pem's public half (signfeed -genkey printed it).
        private const string PublicKey = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE3GB27tqRetBfSsmI21bhn2e2YltjzdI5joxc3/5kQGEQuK4jPPY7lV045ii2eVJTVWgyKE5RHa462eWTtCtYew==";

        /// <summary>The feed in use: a test can point it elsewhere with the UpdateFeed setting.</summary>
        public static string FeedUrl => Settings.AppSettings.LoadValue("UpdateFeed") is { Length: > 0 } f ? f : DefaultFeed;

        /// <summary>False while the address is the placeholder.</summary>
        public static bool Configured => !FeedUrl.Contains("OWNER/REPO", StringComparison.Ordinal);

        public static Version Current { get; } = ParseVersion(
            typeof(AppUpdater).Assembly.GetCustomAttributes(typeof(System.Reflection.AssemblyInformationalVersionAttribute), false)
                .OfType<System.Reflection.AssemblyInformationalVersionAttribute>().FirstOrDefault()?.InformationalVersion.Split('+')[0]) ?? new Version(0, 0, 0);

        /// <summary>Where updates are downloaded to.</summary>
        public static string Folder => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Fetchly", "updates");

        private static HttpClient NewClient()
        {
            var c = new HttpClient(Settings.AppSettings.ProxyHandler()) { Timeout = TimeSpan.FromMinutes(10) };
            c.DefaultRequestHeaders.UserAgent.ParseAdd("Fetchly/" + Current.ToString(3));
            return c;
        }

        /// <summary>The newer version the feed offers, or null when this one is the newest. Throws when
        /// the feed cannot be read or its signature is wrong.</summary>
        public static async Task<AppUpdate?> CheckAsync(CancellationToken ct = default)
        {
            if (!Configured) throw new InvalidOperationException("The address Fetchly checks for updates is not set yet.");
            var feedUri = CheckedUri(FeedUrl);
            using var http = NewClient();
            using var cts = CancellationTokenSource.CreateLinkedTokenSource(ct);
            cts.CancelAfter(TimeSpan.FromSeconds(30));
            var text = await http.GetStringAsync(feedUri, cts.Token);
            var u = Parse(text, feedUri);
            return u.Version > Current ? u : null;
        }

        /// <summary>Reads and checks a feed (public for tests).</summary>
        public static AppUpdate Parse(string text, Uri feedUri)
        {
            byte[] inner, sig;
            try
            {
                using var outer = JsonDocument.Parse(text);
                inner = Convert.FromBase64String(outer.RootElement.GetProperty("feed").GetString() ?? "");
                sig = Convert.FromBase64String(outer.RootElement.GetProperty("sig").GetString() ?? "");
            }
            catch (Exception ex) when (ex is JsonException or FormatException or KeyNotFoundException or InvalidOperationException)
            {
                throw new InvalidDataException("The update information is not in the expected form.");
            }
            using (var ec = ECDsa.Create())
            {
                ec.ImportSubjectPublicKeyInfo(Convert.FromBase64String(PublicKey), out _);
                if (!ec.VerifyData(inner, sig, HashAlgorithmName.SHA256, DSASignatureFormat.Rfc3279DerSequence))
                    throw new InvalidDataException("The update information is not signed by Fetchly: it was ignored.");
            }
            using var doc = JsonDocument.Parse(inner);
            var r = doc.RootElement;
            string S(string name) => r.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";
            var version = ParseVersion(S("version")) ?? throw new InvalidDataException("The update information has no version.");
            var file = S("file");
            // Just a file name, next to the feed: never a path or another site.
            if (file.Length == 0 || file != Path.GetFileName(file) || !file.EndsWith(".exe", StringComparison.OrdinalIgnoreCase))
                throw new InvalidDataException("The update information names no update file.");
            var size = r.TryGetProperty("size", out var sz) && sz.TryGetInt64(out var n) ? n : 0;
            var sha = S("sha256").ToLowerInvariant();
            if (size <= 0 || sha.Length != 64) throw new InvalidDataException("The update information has no size or checksum.");
            return new AppUpdate(version, file, size, sha, ParseVersion(S("min_from")) ?? new Version(0, 0, 0), S("notes"), new Uri(feedUri, Uri.EscapeDataString(file)));
        }

        /// <summary>Downloads the update (or finds it downloaded already) and checks its size and SHA-256
        /// against the signed feed; returns its path. A file that does not match is deleted.</summary>
        public static async Task<string> DownloadAsync(AppUpdate u, IProgress<double>? progress = null, CancellationToken ct = default)
        {
            Directory.CreateDirectory(Folder);
            var path = Path.Combine(Folder, u.File);
            if (File.Exists(path) && await MatchesAsync(path, u, ct)) return path;
            // Older updates are of no use any more.
            foreach (var old in Directory.EnumerateFiles(Folder, "Fetchly-Update-*"))
                try { File.Delete(old); } catch (IOException) { } catch (UnauthorizedAccessException) { }

            var part = path + ".part";
            try
            {
                await FetchAsync(u, part, progress, ct);
            }
            catch
            {
                try { File.Delete(part); } catch (IOException) { } catch (UnauthorizedAccessException) { }
                throw;
            }
            if (!await MatchesAsync(part, u, ct))
            {
                File.Delete(part);
                throw new InvalidDataException("The downloaded update does not match the signed information: it was deleted.");
            }
            File.Move(part, path, overwrite: true);
            return path;
        }

        private static async Task FetchAsync(AppUpdate u, string part, IProgress<double>? progress, CancellationToken ct)
        {
            using (var http = NewClient())
            using (var resp = await http.GetAsync(CheckedUri(u.Url.ToString()), HttpCompletionOption.ResponseHeadersRead, ct))
            {
                resp.EnsureSuccessStatusCode();
                await using var src = await resp.Content.ReadAsStreamAsync(ct);
                await using var dst = new FileStream(part, FileMode.Create, FileAccess.Write, FileShare.None);
                var buf = new byte[81920];
                long done = 0;
                int got;
                while ((got = await src.ReadAsync(buf, ct)) > 0)
                {
                    done += got;
                    if (done > u.Size) throw new InvalidDataException("The update is bigger than it should be: it was not kept.");
                    await dst.WriteAsync(buf.AsMemory(0, got), ct);
                    progress?.Report((double)done / u.Size);
                }
            }
        }

        private static async Task<bool> MatchesAsync(string path, AppUpdate u, CancellationToken ct)
        {
            if (new FileInfo(path).Length != u.Size) return false;
            await using var f = File.OpenRead(path);
            var hash = Convert.ToHexString(await SHA256.HashDataAsync(f, ct)).ToLowerInvariant();
            return CryptographicOperations.FixedTimeEquals(Encoding.ASCII.GetBytes(hash), Encoding.ASCII.GetBytes(u.Sha256));
        }

        /// <summary>Starts the update, silently; the caller then closes Fetchly. The update starts Fetchly
        /// again when it is done. Its log goes to the updates folder.</summary>
        public static async Task StartInstallAsync(string path, AppUpdate u)
        {
            // Checked once more right before it runs: nothing may have changed it on disk since.
            if (!await MatchesAsync(path, u, CancellationToken.None))
                throw new InvalidDataException("The downloaded update changed on disk: it was not run.");
            var log = Path.Combine(Folder, "install.log");
            var psi = new ProcessStartInfo(path, "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /RELAUNCH=1 \"/LOG=" + log + "\"")
            {
                UseShellExecute = true, // the update asks for administrator rights itself when Fetchly is installed for all users
                WorkingDirectory = Folder,
            };
            Process.Start(psi)?.Dispose();
        }

        /// <summary>https, or http to this computer (a test server).</summary>
        private static Uri CheckedUri(string s)
        {
            if (!Uri.TryCreate(s, UriKind.Absolute, out var u) || !(u.Scheme == Uri.UriSchemeHttps || (u.Scheme == Uri.UriSchemeHttp && u.IsLoopback)))
                throw new InvalidOperationException("Updates are only fetched over https.");
            return u;
        }

        private static Version? ParseVersion(string? s)
        {
            if (string.IsNullOrWhiteSpace(s) || !Version.TryParse(s.Trim(), out var v)) return null;
            return new Version(v.Major, v.Minor, Math.Max(v.Build, 0));
        }
    }
}
