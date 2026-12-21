using Fetchly.Settings;
using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Linq;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    /// <summary>Result of an update check.</summary>
    public sealed record YtDlpUpdateResult(bool Ok, bool Updated, string? Version, string Message);

    /// <summary>
    /// The yt-dlp the app runs. Sites change often and an old yt-dlp quietly stops working on
    /// them, so it must be able to update itself, which an installed app's folder (Program Files)
    /// does not allow. The app therefore runs a copy in %LOCALAPPDATA%\Fetchly\tools, made from the
    /// one it ships with, and updates that copy with yt-dlp's own "-U". The shipped one replaces the
    /// copy only when an app update brings a newer one.
    /// </summary>
    public static class YtDlpTool
    {
        private static readonly string Bundled = Path.Combine(AppContext.BaseDirectory, "core", "yt-dlp.exe");

        public static readonly string ToolsDir = Path.Combine(
            Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Fetchly", "tools");

        public static readonly string LocalPath = Path.Combine(ToolsDir, "yt-dlp.exe");

        /// <summary>How often an automatic update check runs.</summary>
        public static readonly TimeSpan CheckEvery = TimeSpan.FromDays(1);

        private static readonly SemaphoreSlim Busy = new(1, 1);   // one update at a time

        /// <summary>
        /// The yt-dlp to give the engine: the local copy, made or refreshed from the shipped one if
        /// needed. Falls back to the shipped one if the copy can't be made; null when there is none.
        /// Fast in the usual case (no copy needed): it only compares file sizes and dates.
        /// </summary>
        public static string? Prepare()
        {
            // The folder build starts in about 0.5 s where the one-file build needs 1.4 s (it unpacks
            // itself on every run), and every scan runs yt-dlp: use it once it has been fetched.
            if (NewestFolderBuild() is { } dir) return dir.Exe;
            if (!File.Exists(Bundled))
                return File.Exists(LocalPath) ? LocalPath : null;
            try
            {
                var stamp = Stamp(Bundled);
                if (File.Exists(LocalPath) && AppSettings.LoadYtDlpBundledStamp() == stamp)
                    return LocalPath;   // the shipped one has not changed since it was last copied

                // First run, or the app was updated: copy unless the local one is already newer.
                if (!File.Exists(LocalPath) || IsNewer(VersionOf(Bundled), VersionOf(LocalPath)))
                {
                    Directory.CreateDirectory(ToolsDir);
                    var tmp = LocalPath + ".new";
                    File.Copy(Bundled, tmp, overwrite: true);
                    File.Move(tmp, LocalPath, overwrite: true);
                }
                AppSettings.SaveYtDlpBundledStamp(stamp);
                return LocalPath;
            }
            catch (Exception)
            {
                return Bundled;   // a read-only or full profile: run the shipped one, without updates
            }
        }

        private static string Stamp(string path)
        {
            var fi = new FileInfo(path);
            return fi.Length.ToString(CultureInfo.InvariantCulture) + "@" +
                   fi.LastWriteTimeUtc.Ticks.ToString(CultureInfo.InvariantCulture);
        }

        /// <summary>yt-dlp versions are dates, "2026.08.19" or "2026.08.19.1".</summary>
        public static bool IsNewer(string? a, string? b)
        {
            if (a == null) return false;
            if (b == null) return true;
            var pa = a.Split('.'); var pb = b.Split('.');
            for (int i = 0; i < Math.Max(pa.Length, pb.Length); i++)
            {
                int x = i < pa.Length && int.TryParse(pa[i], out var v1) ? v1 : 0;
                int y = i < pb.Length && int.TryParse(pb[i], out var v2) ? v2 : 0;
                if (x != y) return x > y;
            }
            return false;
        }

        private static string? VersionOf(string exe)
        {
            var (code, output) = Run(exe, TimeSpan.FromSeconds(30), CancellationToken.None, "--version").GetAwaiter().GetResult();
            var v = output.Trim();
            return code == 0 && v.Length > 0 && v.Length < 40 ? v : null;
        }

        // ---------- the folder build (yt-dlp_win.zip) ----------

        private const string Releases = "https://github.com/yt-dlp/yt-dlp/releases";
        private const string FolderPrefix = "yt-dlp-";

        /// <summary>The newest folder build in the tools folder ("yt-dlp-2026.12.12\yt-dlp.exe"), or null.</summary>
        private static (string Version, string Exe)? NewestFolderBuild()
        {
            try
            {
                if (!Directory.Exists(ToolsDir)) return null;
                (string Version, string Exe)? best = null;
                foreach (var d in Directory.GetDirectories(ToolsDir, FolderPrefix + "*"))
                {
                    var v = Path.GetFileName(d)[FolderPrefix.Length..];
                    var exe = Path.Combine(d, "yt-dlp.exe");
                    if (File.Exists(exe) && File.Exists(Path.Combine(d, ".ok")) && (best == null || IsNewer(v, best.Value.Version)))
                        best = (v, exe);
                }
                return best;
            }
            catch (Exception) { return null; }
        }

        /// <summary>Whether the folder build still has to be fetched.</summary>
        public static bool NeedsFolderBuild => NewestFolderBuild() == null;

        /// <summary>The latest release's version, from where GitHub's "latest" page redirects to.</summary>
        private static async Task<string?> LatestVersionAsync(HttpClient http, CancellationToken ct)
        {
            using var req = new HttpRequestMessage(HttpMethod.Head, Releases + "/latest");
            using var resp = await http.SendAsync(req, ct);
            var final = resp.RequestMessage?.RequestUri?.AbsolutePath ?? "";
            var tag = final[(final.LastIndexOf('/') + 1)..];
            return tag.Length > 0 && char.IsDigit(tag[0]) ? tag : null;
        }

        /// <summary>
        /// Fetches the latest folder build into tools\yt-dlp-&lt;version&gt;, checked against the release's
        /// SHA2-256SUMS, unless that version is already there. A new version gets its own folder, so a
        /// yt-dlp that is running is never replaced under it; older folders are removed when free.
        /// Returns the version now available, or null when there is nothing newer.
        /// </summary>
        private static async Task<string?> FetchFolderBuildAsync(CancellationToken ct)
        {
            using var http = new HttpClient(Fetchly.Settings.AppSettings.ProxyHandler()) { Timeout = TimeSpan.FromMinutes(10) };   // through the proxy chosen in Settings
            http.DefaultRequestHeaders.UserAgent.ParseAdd("Fetchly");
            var latest = await LatestVersionAsync(http, ct) ?? throw new InvalidOperationException("Unable to obtain version info");
            var have = NewestFolderBuild();
            if (have != null && !IsNewer(latest, have.Value.Version)) return null;

            var baseUrl = $"{Releases}/download/{latest}/";
            var sums = await http.GetStringAsync(baseUrl + "SHA2-256SUMS", ct);
            var want = sums.Split('\n')
                .Select(l => l.Trim().Split(' ', 2, StringSplitOptions.RemoveEmptyEntries))
                .FirstOrDefault(p => p.Length == 2 && p[1].Trim().TrimStart('*') == "yt-dlp_win.zip")?[0];
            if (want == null) throw new InvalidOperationException("Unable to download: no checksum for yt-dlp_win.zip");

            Directory.CreateDirectory(ToolsDir);
            var zip = Path.Combine(ToolsDir, "yt-dlp_win.zip.part");
            await using (var src = await http.GetStreamAsync(baseUrl + "yt-dlp_win.zip", ct))
            await using (var dst = File.Create(zip))
                await src.CopyToAsync(dst, ct);
            string got;
            await using (var f = File.OpenRead(zip))
                got = Convert.ToHexString(await SHA256.HashDataAsync(f, ct));
            if (!string.Equals(got, want, StringComparison.OrdinalIgnoreCase))
            {
                File.Delete(zip);
                throw new InvalidOperationException("Unable to download: the file did not match its checksum");
            }

            var dir = Path.Combine(ToolsDir, FolderPrefix + latest);
            if (Directory.Exists(dir)) Directory.Delete(dir, recursive: true);   // a half-made one
            ZipFile.ExtractToDirectory(zip, dir);
            File.Delete(zip);
            var exe = Path.Combine(dir, "yt-dlp.exe");
            if (!File.Exists(exe) || VersionOf(exe) == null)
                throw new InvalidOperationException("Unable to download: the new yt-dlp does not start");
            await File.WriteAllTextAsync(Path.Combine(dir, ".ok"), latest, ct);   // complete and working

            foreach (var old in Directory.GetDirectories(ToolsDir, FolderPrefix + "*"))
                if (!string.Equals(old, dir, StringComparison.OrdinalIgnoreCase))
                    try { Directory.Delete(old, recursive: true); } catch (Exception) { /* in use: next time */ }
            return latest;
        }

        /// <summary>The version of the yt-dlp the app runs, or null if it can't tell.</summary>
        public static async Task<string?> GetVersionAsync(CancellationToken ct = default)
        {
            var exe = NewestFolderBuild()?.Exe ?? (File.Exists(LocalPath) ? LocalPath : Bundled);
            if (!File.Exists(exe)) return null;
            var (code, output) = await Run(exe, TimeSpan.FromSeconds(30), ct, "--version");
            var v = output.Trim();
            return code == 0 && v.Length > 0 && v.Length < 40 ? v : null;
        }

        /// <summary>Whether an automatic check is due (turned on, and not checked in the last day).</summary>
        public static bool AutoCheckDue()
            => AppSettings.LoadYtDlpAutoUpdate() &&
               (NeedsFolderBuild || AppSettings.LoadYtDlpLastCheck() is not { } last || DateTime.UtcNow - last > CheckEvery);

        /// <summary>
        /// Asks yt-dlp to update itself ("yt-dlp -U": it downloads the latest release from GitHub
        /// and replaces itself). Only the local copy is updated, never the shipped one.
        /// </summary>
        public static async Task<YtDlpUpdateResult> UpdateAsync(CancellationToken ct = default)
        {
            // The folder build: fetched from GitHub's latest release (it can't update itself).
            string? folderError = null;
            if (await Busy.WaitAsync(0, ct))
            {
                try
                {
                    var before = NewestFolderBuild()?.Version;
                    var got = await FetchFolderBuildAsync(ct);
                    AppSettings.SaveYtDlpLastCheck(DateTime.UtcNow);
                    if (got != null)
                        return new(true, true, got, before == null
                            ? $"Fetchly now uses the faster yt-dlp {got} (from the next start)."
                            : $"yt-dlp was updated to {got} (from the next start).");
                    return new(true, false, before, $"yt-dlp is up to date ({before}).");
                }
                catch (OperationCanceledException) { throw; }
                catch (Exception ex) { folderError = ex.Message; }
                finally { Busy.Release(); }
            }
            if (!NeedsFolderBuild)
                return new(false, false, NewestFolderBuild()?.Version, FailureText(folderError ?? ""));

            if (!File.Exists(LocalPath))
                return new(false, false, null, "yt-dlp can't update itself here (its copy in your profile is missing).");
            if (!await Busy.WaitAsync(0, ct))
                return new(false, false, null, "An update check is already running.");
            try
            {
                var before = await GetVersionAsync(ct);
                var (code, output) = await Run(LocalPath, TimeSpan.FromMinutes(10), ct, "-U", "--no-colors");
                var after = await GetVersionAsync(ct);
                // Only a check that got an answer counts: after a failure the next start tries again.
                if (after != null && before != null && after != before)
                {
                    AppSettings.SaveYtDlpLastCheck(DateTime.UtcNow);
                    return new(true, true, after, $"yt-dlp was updated to {after}.");
                }
                if (code == 0 && after != null && !output.Contains("ERROR:", StringComparison.Ordinal))
                {
                    AppSettings.SaveYtDlpLastCheck(DateTime.UtcNow);
                    return new(true, false, after, $"yt-dlp is up to date ({after}).");
                }
                return new(false, false, after, FailureText(output));
            }
            catch (OperationCanceledException) { throw; }
            catch (Exception ex)
            {
                return new(false, false, null, "Could not update yt-dlp: " + ex.Message);
            }
            finally { Busy.Release(); }
        }

        /// <summary>Why an update failed, in words a user can act on.</summary>
        private static string FailureText(string output)
        {
            if (output.Contains("Unable to obtain version info", StringComparison.Ordinal) ||
                output.Contains("Unable to download", StringComparison.Ordinal) ||
                output.Contains("getaddrinfo failed", StringComparison.Ordinal) ||
                output.Contains("Connection aborted", StringComparison.Ordinal))
                return "Could not reach GitHub to check for a newer yt-dlp. Check your internet connection and try again later.";
            if (output.Contains("Permission denied", StringComparison.OrdinalIgnoreCase) ||
                output.Contains("Access is denied", StringComparison.OrdinalIgnoreCase))
                return "yt-dlp could not replace itself (the file is in use or protected). Close Fetchly's downloads and try again.";
            return "Could not update yt-dlp: " + LastLine(output);
        }

        private static string LastLine(string output)
        {
            var lines = output.Trim().Split('\n', StringSplitOptions.RemoveEmptyEntries);
            var last = lines.Length > 0 ? lines[^1].Trim() : "no answer";
            return last.StartsWith("ERROR: ", StringComparison.Ordinal) ? last[7..] : last;
        }

        /// <summary>Runs exe with args; returns its exit code and everything it printed.</summary>
        private static async Task<(int Code, string Output)> Run(string exe, TimeSpan timeout, CancellationToken ct, params string[] args)
        {
            var psi = new ProcessStartInfo(exe)
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                StandardOutputEncoding = Encoding.UTF8,
                StandardErrorEncoding = Encoding.UTF8,
            };
            foreach (var a in args) psi.ArgumentList.Add(a);
            using var p = Process.Start(psi) ?? throw new InvalidOperationException("Could not start yt-dlp.");
            var stdout = p.StandardOutput.ReadToEndAsync(ct);
            var stderr = p.StandardError.ReadToEndAsync(ct);
            using var cts = CancellationTokenSource.CreateLinkedTokenSource(ct);
            cts.CancelAfter(timeout);
            try { await p.WaitForExitAsync(cts.Token); }
            catch (OperationCanceledException)
            {
                try { p.Kill(entireProcessTree: true); } catch (Exception) { }
                if (ct.IsCancellationRequested) throw;
                return (-1, "yt-dlp took too long to answer.");
            }
            return (p.ExitCode, (await stdout) + (await stderr));
        }
    }
}
