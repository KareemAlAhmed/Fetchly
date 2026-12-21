using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    public readonly record struct CoreInfo(int Port, string Token);
    public sealed class CoreProcess : IDisposable
    {
        private readonly string _exePath;
        private readonly string _downloadFolder;
        private readonly string? _ffmpegPath;
        private readonly Func<string?>? _ytDlpPath;   // resolved on a worker thread at each start (it may copy files)
        private readonly TimeSpan _startupTimeout;

        private readonly object _gate = new();
        private readonly ConcurrentQueue<string> _stderrTail = new();
        private Task<CoreInfo>? _starting;
        private Process? _proc;
        private CoreInfo _info;
        private bool _disposed;

        public CoreProcess(string exePath, string downloadFolder, string? ffmpegPath = null,
                           Func<string?>? ytDlpPath = null, TimeSpan? startupTimeout = null)
        {
            _exePath = exePath;
            _downloadFolder = downloadFolder;
            _ffmpegPath = ffmpegPath;
            _ytDlpPath = ytDlpPath;
            _startupTimeout = startupTimeout ?? TimeSpan.FromSeconds(15);
        }

        public bool IsRunning => _proc is { HasExited: false };

        /// <summary>The last lines the server wrote to stderr (useful in error messages).</summary>
        public string Diagnostics => string.Join(Environment.NewLine, _stderrTail);

        /// <summary>Starts the server if needed and returns where it listens. Safe to call from
        /// anywhere, any number of times: there is only ever one server process.</summary>
        public Task<CoreInfo> StartAsync()
        {
            lock (_gate)
            {
                if (_disposed) throw new ObjectDisposedException(nameof(CoreProcess));
                if (_starting != null && _proc is { HasExited: true })
                {
                    _proc.Dispose();      // it died on its own: allow a fresh start
                    _proc = null;
                    _starting = null;
                }
                return _starting ??= LaunchAsync();
            }
        }

        private async Task<CoreInfo> LaunchAsync()
        {
            await Task.Yield();   // so a failure below can never run before _starting is assigned
            try
            {
                return await LaunchCoreAsync();
            }
            catch
            {
                lock (_gate) { _starting = null; }
                throw;
            }
        }

        private async Task<CoreInfo> LaunchCoreAsync()
        {
            if (!File.Exists(_exePath))
                throw new FileNotFoundException("The download service was not found.", _exePath);

            var psi = new ProcessStartInfo(_exePath)
            {
                UseShellExecute = false,
                CreateNoWindow = true,                 // no console window
                RedirectStandardInput = true,          // keep it open: closing it tells the server to exit
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                StandardOutputEncoding = Encoding.UTF8,
                // The server also looks for yt-dlp / ffmpeg in its working directory.
                WorkingDirectory = Path.GetDirectoryName(Path.GetFullPath(_exePath))!,
            };
            psi.ArgumentList.Add("-out");
            psi.ArgumentList.Add(_downloadFolder);
            psi.ArgumentList.Add("-exit-on-stdin-close");
            psi.ArgumentList.Add("-log");
            psi.ArgumentList.Add(Fetchly.Service.ApiService.ActivityLogPath);
            // The engine keeps its download list here, so paused and unfinished downloads survive a restart.
            psi.ArgumentList.Add("-state");
            psi.ArgumentList.Add(Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Fetchly", "engine"));
            // How many downloads run at once (changed later through PUT /v1/settings).
            psi.ArgumentList.Add("-max-active");
            psi.ArgumentList.Add(Fetchly.Settings.AppSettings.LoadMaxActive().ToString(System.Globalization.CultureInfo.InvariantCulture));
            if (!Fetchly.Settings.AppSettings.LoadBrowserLogins()) psi.ArgumentList.Add("-no-browser-logins");
            // The speed limit for all downloads together (changed later through PUT /v1/settings).
            if (Fetchly.Settings.AppSettings.LoadSpeedLimitKB() is var kb and > 0)
            {
                psi.ArgumentList.Add("-speed-limit");
                psi.ArgumentList.Add((kb * 1024L).ToString(System.Globalization.CultureInfo.InvariantCulture));
            }
            // The proxy goes in the environment, so its password is not on the command line.
            if (Fetchly.Settings.AppSettings.EngineProxy(Fetchly.Settings.AppSettings.LoadProxy()) is { Length: > 0 } proxy)
                psi.Environment["MEDIADETECT_PROXY"] = proxy;
            // The browser pairing code too: a secret.
            if (Fetchly.Settings.AppSettings.LoadPairingCode() is { Length: > 0 } pairing)
                psi.Environment["MEDIADETECT_PAIRING"] = pairing;
            if (!string.IsNullOrEmpty(_ffmpegPath)) { psi.ArgumentList.Add("-ffmpeg"); psi.ArgumentList.Add(_ffmpegPath); }
            var ytdlp = _ytDlpPath == null ? null : await Task.Run(_ytDlpPath);
            if (!string.IsNullOrEmpty(ytdlp)) { psi.ArgumentList.Add("-ytdlp"); psi.ArgumentList.Add(ytdlp); }

            while (_stderrTail.TryDequeue(out _)) { }
            var p = Process.Start(psi) ?? throw new InvalidOperationException("Could not start the download service.");
            var stderrPump = Task.Run(() => PumpStderrAsync(p));   // an unread pipe would eventually block the server

            try
            {
                var readLine = p.StandardOutput.ReadLineAsync();
                var winner = await Task.WhenAny(readLine, Task.Delay(_startupTimeout));
                if (winner != readLine)
                    throw new TimeoutException($"The download service did not start within {_startupTimeout.TotalSeconds:0} seconds.");

                var line = await readLine;
                if (line == null)   // stdout closed: the process exited before saying "ready"
                {
                    p.WaitForExit(1000);
                    await Task.WhenAny(stderrPump, Task.Delay(1000));   // let its last words arrive
                    throw new InvalidOperationException("The download service stopped while starting. " + Diagnostics);
                }

                using var doc = JsonDocument.Parse(line);
                var root = doc.RootElement;
                if (root.GetProperty("event").GetString() != "ready")
                    throw new InvalidOperationException("Unexpected first line from the download service: " + line);

                var info = new CoreInfo(root.GetProperty("port").GetInt32(), root.GetProperty("token").GetString()!);
                _ = Task.Run(() => DrainAsync(p.StandardOutput));
                lock (_gate)
                {
                    _proc = p;
                    _info = info;
                }
                return info;
            }
            catch
            {
                Kill(p);
                p.Dispose();
                throw;
            }
        }

        private async Task PumpStderrAsync(Process p)
        {
            try
            {
                string? line;
                while ((line = await p.StandardError.ReadLineAsync()) != null)
                {
                    _stderrTail.Enqueue(line);
                    while (_stderrTail.Count > 20) _stderrTail.TryDequeue(out _);
                }
            }
            catch (Exception) { /* the process went away */ }
        }

        private static async Task DrainAsync(StreamReader r)
        {
            try { while (await r.ReadLineAsync() != null) { } }
            catch (Exception) { }
        }

        /// <summary>Stops the server: first politely (it cancels downloads and removes temp files),
        /// then by closing its stdin, and only then by force. Blocks for at most a few seconds.</summary>
        public void Dispose()
        {
            Process? p;
            CoreInfo info;
            lock (_gate)
            {
                if (_disposed) return;
                _disposed = true;
                p = _proc;
                info = _info;
                _proc = null;
                _starting = null;
            }
            if (p == null) return;

            try
            {
                if (!p.HasExited)
                {
                    try
                    {
                        using var http = new HttpClient(new SocketsHttpHandler { UseProxy = false }) { Timeout = TimeSpan.FromSeconds(2) };
                        using var req = new HttpRequestMessage(HttpMethod.Post, $"http://127.0.0.1:{info.Port}/v1/shutdown");
                        req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", info.Token);
                        req.Headers.TryAddWithoutValidation("X-Fetchly-Origin", "Fetchly closing");
                        http.Send(req).Dispose();
                    }
                    catch (Exception) { /* fall through to the next step */ }

                    if (!p.WaitForExit(4000))
                    {
                        try { p.StandardInput.Close(); } catch (Exception) { }
                        if (!p.WaitForExit(2000)) Kill(p);
                    }
                }
            }
            finally
            {
                p.Dispose();
            }
        }

        private static void Kill(Process p)
        {
            try { if (!p.HasExited) p.Kill(entireProcessTree: true); }
            catch (Exception) { }
        }
    }
}
