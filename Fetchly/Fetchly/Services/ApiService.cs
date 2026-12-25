
using Fetchly.Exceptions;
using Fetchly.Models;
using Fetchly.Services;
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Net.Http.Json;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks; 
using System.Xml.Linq;

namespace Fetchly.Service
{
    public sealed record CoreHealth(bool Ffmpeg, bool YtDlp, bool Deno, string Version);

    public class DataModel
    {
        public string Message { get; set; }
    }
    public class ApiService
    {
        private  readonly CoreProcess Core = new( exePath: Path.Combine(AppContext.BaseDirectory, "core", "mediadetectd.exe"), downloadFolder: global::Fetchly.Settings.AppSettings.LoadDownloadFolder(),
            // The ffmpeg shipped with the app, and the self-updating copy of yt-dlp (see YtDlpTool),
            // so other copies on PATH can't stand in for them.
            ffmpegPath: Bundled("ffmpeg.exe"), ytDlpPath: YtDlpTool.Prepare);

        /// <summary>A tool shipped in the app's core folder, or null to let the engine search for one.</summary>
        private static string? Bundled(string name)
        {
            var p = Path.Combine(AppContext.BaseDirectory, "core", name);
            return File.Exists(p) ? p : null;
        }
        public readonly string baseURL = "http://localhost:8080/";
        // The engine is on this computer: never through a proxy.
        private static readonly HttpClient MediaClient = new(new SocketsHttpHandler { UseProxy = false }) { Timeout = TimeSpan.FromMinutes(3) };
        public  void StopCore() => Core.Dispose();

        /// <summary>The last lines the engine wrote to its error output, for "Copy details".</summary>
        public string CoreDiagnostics => Core.Diagnostics;

        /// <summary>Optional: call at startup so the first scan doesn't wait for the server to launch.</summary>
        public  async Task WarmUpAsync()
        {
            try { await Core.StartAsync(); } catch (Exception) { /* retried on the first real call */ }
        }

        // The action in the window behind the requests made now (see Because).
        private static readonly AsyncLocal<string?> CurrentAction = new();

        /// <summary>For the activity log, when a button was pressed with no key or click seen: the
        /// Avalonia methods it came through (UI Automation, a pointer event, ...), outermost last.</summary>
        public static string InputPath()
        {
            var names = new List<string>();
            foreach (var f in new System.Diagnostics.StackTrace(1, false).GetFrames())
            {
                var m = f.GetMethod();
                var t = m?.DeclaringType;
                if (t?.Namespace is not { } ns || !ns.StartsWith("Avalonia")) continue;
                var n = t.Name + "." + m!.Name;
                if (names.Count == 0 || names[^1] != n) names.Add(n);
                if (names.Count == 10) break;
            }
            return names.Count == 0 ? "no Avalonia code" : string.Join(" < ", names);
        }

        /// <summary>Names the action in the window that the requests made inside the using block come
        /// from ("Clear finished", "New download: Download (click)"). The engine writes it to the
        /// activity log with each change, so the log tells why a download started or a row went.</summary>
        public static IDisposable Because(string action)
        {
            var before = CurrentAction.Value;
            CurrentAction.Value = action;
            return new Restore(() => CurrentAction.Value = before);
        }

        private sealed class Restore(Action undo) : IDisposable
        {
            public void Dispose() => undo();
        }

        /// <summary>Where the engine writes its activity log.</summary>
        public static string ActivityLogPath => Path.Combine(
            Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "Fetchly", "logs", "activity.log");

        private  async Task<string> SendToCoreAsync(HttpMethod method, string path, object? body, CancellationToken ct)
        {
            var info = await Core.StartAsync();    // starts on first use, restarts if it died
            using var req = new HttpRequestMessage(method, $"http://127.0.0.1:{info.Port}{path}");
            req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", info.Token);
            if (CurrentAction.Value is { Length: > 0 } action)
                req.Headers.TryAddWithoutValidation("X-Fetchly-Origin", new string(action.Select(c => c < 32 || c > 126 ? '?' : c).ToArray()));
            if (body != null)
                req.Content = new StringContent(JsonSerializer.Serialize(body), Encoding.UTF8, "application/json");

            using var response = await MediaClient.SendAsync(req, ct);
            var text = await response.Content.ReadAsStringAsync(ct);
            if (!response.IsSuccessStatusCode)
                throw new ApiException((int)response.StatusCode, text);
            return text;
        }

        public async Task<ScanResponse> ScanLinkAsync(string url, CancellationToken ct = default)
        { 
            var text = await SendToCoreAsync(HttpMethod.Post, "/v1/scan", new { url }, ct);
            return JsonSerializer.Deserialize<ScanResponse>(text, new JsonSerializerOptions { PropertyNameCaseInsensitive = true })
                   ?? throw new ApiException(200, "Empty response from the download service.");
        }

        /// <summary>POST /v1/browser/{id}/scan: scans what the browser extension handed over (once).</summary>
        public async Task<ScanResponse> ScanBrowserAsync(string id, CancellationToken ct = default)
        {
            var text = await SendToCoreAsync(HttpMethod.Post, $"/v1/browser/{Uri.EscapeDataString(id)}/scan", null, ct);
            return JsonSerializer.Deserialize<ScanResponse>(text, new JsonSerializerOptions { PropertyNameCaseInsensitive = true })
                   ?? throw new ApiException(200, "Empty response from the download service.");
        }

        /// <summary>POST /v1/plan: the file name, kind, extension and size a download of these rows would have.</summary>
        public async Task<PlanResponse> PlanAsync(string scanId, string select, CancellationToken ct = default)
        {
            var text = await SendToCoreAsync(HttpMethod.Post, "/v1/plan", new { scan_id = scanId, select }, ct);
            return JsonSerializer.Deserialize<PlanResponse>(text, new JsonSerializerOptions { PropertyNameCaseInsensitive = true })
                   ?? throw new ApiException(200, "Empty response from the download service.");
        }

        /// <summary>POST /v1/downloads with everything the New download dialog chose. name null = the engine's;
        /// paused = add it without starting ("Download later").</summary>
        /// onExists: "rename", "overwrite" or "ask" (a taken name is refused with 409 file_exists, see <see cref="IsFileExists"/>).
        public async Task<DownloadJobInfo> StartDownloadAsync(string scanId, string select, string? name, string outDir, int conns, bool paused, CancellationToken ct = default, string onExists = "rename", IReadOnlyList<string>? subs = null, string? queue = null)
        {
            var text = await SendToCoreAsync(HttpMethod.Post, "/v1/downloads", new { scan_id = scanId, select, name = name ?? "", out_dir = outDir, conns, paused, on_exists = onExists, subs = subs ?? Array.Empty<string>(), queue = queue ?? "" }, ct);
            return JsonSerializer.Deserialize<DownloadJobInfo>(text, new JsonSerializerOptions { PropertyNameCaseInsensitive = true })
                   ?? throw new ApiException(202, "Empty response from the download service.");
        }

        public async Task<DownloadJobInfo> StartDownloadAsync(string scanId, string select, CancellationToken ct = default)
        {
            var text = await SendToCoreAsync(HttpMethod.Post, "/v1/downloads", new { scan_id = scanId, select, out_dir = global::Fetchly.Settings.AppSettings.LoadDownloadFolder(), conns = global::Fetchly.Settings.AppSettings.LoadConnections() }, ct);
            return JsonSerializer.Deserialize<DownloadJobInfo>(text, new JsonSerializerOptions { PropertyNameCaseInsensitive = true })
                   ?? throw new ApiException(202, "Empty response from the download service.");
        }

        /// <summary>The engine refused a download because a file of that name is already there ("ask").</summary>
        public static bool IsFileExists(Exception ex) => ex is ApiException { StatusCode: 409 } a && a.Body.Contains("\"file_exists\"");

        public  Task<CoreInfo> GetCoreAsync() => Core.StartAsync();

        /// <summary>POST /v1/downloads/{id}/cancel. The final state arrives as a "job" event.</summary>
        public Task CancelDownloadAsync(string id, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Post, $"/v1/downloads/{Uri.EscapeDataString(id)}/cancel", null, ct);

        /// <summary>POST /v1/downloads/{id}/pause: stops a running download and keeps what it has.</summary>
        public Task PauseDownloadAsync(string id, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Post, $"/v1/downloads/{Uri.EscapeDataString(id)}/pause", null, ct);

        /// <summary>POST /v1/downloads/{id}/resume: continues a paused or failed download where it stopped.</summary>
        public Task ResumeDownloadAsync(string id, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Post, $"/v1/downloads/{Uri.EscapeDataString(id)}/resume", null, ct);

        /// <summary>POST /v1/downloads/{id}/move: to is top, up, down or bottom, among the downloads waiting to start.</summary>
        public Task MoveDownloadAsync(string id, string to, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Post, $"/v1/downloads/{Uri.EscapeDataString(id)}/move", new { to }, ct);

        /// <summary>PUT /v1/settings: how many downloads run at once (1-16). Raising it starts queued ones.</summary>
        public Task SetMaxActiveAsync(int n, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Put, "/v1/settings", new Dictionary<string, int> { ["max_active"] = n }, ct);

        /// <summary>PUT /v1/settings: the most bytes per second all downloads together may use; 0 = no limit.
        /// Running downloads slow down or speed up at once.</summary>
        public Task SetSpeedLimitAsync(long bytesPerSecond, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Put, "/v1/settings", new Dictionary<string, long> { ["speed_limit"] = bytesPerSecond }, ct);

        /// <summary>PUT /v1/settings: the proxy for every connection of the engine ("" = none).</summary>
        public Task SetProxyAsync(string proxy, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Put, "/v1/settings", new Dictionary<string, string> { ["proxy"] = proxy }, ct);

        /// <summary>PUT /v1/settings: whether the browser's cookies sent with a page are used (videos that need a login).</summary>
        public Task SetBrowserLoginsAsync(bool on, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Put, "/v1/settings", new Dictionary<string, bool> { ["browser_logins"] = on }, ct);

        /// <summary>PUT /v1/settings: the code that pairs the browser extension ("" = unpaired).</summary>
        public Task SetPairingAsync(string code, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Put, "/v1/settings", new Dictionary<string, string> { ["pairing"] = code }, ct);

        /// <summary>GET /v1/settings "bridge": "off" (not paired), "waiting" (the browser is not connected) or "connected".</summary>
        public async Task<string> GetBridgeStatusAsync(CancellationToken ct = default)
        {
            var text = await SendToCoreAsync(HttpMethod.Get, "/v1/settings", null, ct);
            try { return JsonDocument.Parse(text).RootElement.GetProperty("bridge").GetString() ?? "off"; }
            catch { return "off"; }
        }

        /// <summary>POST /v1/queue/start: resumes the downloads waiting for the schedule; returns how many.</summary>
        public async Task<int> StartQueueAsync(CancellationToken ct = default)
            => CountOf(await SendToCoreAsync(HttpMethod.Post, "/v1/queue/start", null, ct), "started");

        /// <summary>POST /v1/queue/stop: pauses what runs or waits, for the next scheduled start; returns how many.</summary>
        public async Task<int> StopQueueAsync(CancellationToken ct = default)
            => CountOf(await SendToCoreAsync(HttpMethod.Post, "/v1/queue/stop", null, ct), "stopped");

        // ---------- queues ----------

        private static readonly JsonSerializerOptions QueueJson = new() { PropertyNameCaseInsensitive = true };

        private static QueueInfo QueueOf(string json)
            => JsonSerializer.Deserialize<QueueInfo>(json, QueueJson) ?? throw new ApiException(200, "Empty response from the download service.");

        /// <summary>POST /v1/queues: a new queue, stopped, running max downloads at once when started.</summary>
        public async Task<QueueInfo> CreateQueueAsync(string name, int max, CancellationToken ct = default)
            => QueueOf(await SendToCoreAsync(HttpMethod.Post, "/v1/queues", new { name, max }, ct));

        /// <summary>PATCH /v1/queues/{id}: a new name.</summary>
        public async Task<QueueInfo> RenameQueueAsync(string id, string name, CancellationToken ct = default)
            => QueueOf(await SendToCoreAsync(HttpMethod.Patch, $"/v1/queues/{Uri.EscapeDataString(id)}", new { name }, ct));

        /// <summary>PATCH /v1/queues/{id}: how many run at once (not for the main queue: that is the overall setting).</summary>
        public async Task<QueueInfo> SetQueueMaxAsync(string id, int max, CancellationToken ct = default)
            => QueueOf(await SendToCoreAsync(HttpMethod.Patch, $"/v1/queues/{Uri.EscapeDataString(id)}", new { max }, ct));

        /// <summary>POST /v1/queues/{id}/start or /stop. Stopping sends its running downloads back to the front of its line.</summary>
        public async Task<QueueInfo> RunQueueAsync(string id, bool run, CancellationToken ct = default)
            => QueueOf(await SendToCoreAsync(HttpMethod.Post, $"/v1/queues/{Uri.EscapeDataString(id)}/{(run ? "start" : "stop")}", null, ct));

        /// <summary>DELETE /v1/queues/{id}: its downloads move to the main queue.</summary>
        public Task DeleteQueueAsync(string id, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Delete, $"/v1/queues/{Uri.EscapeDataString(id)}", null, ct);

        /// <summary>POST /v1/downloads/{id}/queue: moves a download to another queue (waiting ones join the back of its line).</summary>
        public Task MoveToQueueAsync(string id, string queue, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Post, $"/v1/downloads/{Uri.EscapeDataString(id)}/queue", new { queue }, ct);

        private static int CountOf(string json, string key)
        {
            try { return System.Text.Json.JsonDocument.Parse(json).RootElement.GetProperty(key).GetInt32(); }
            catch { return 0; }
        }

        /// <summary>DELETE /v1/downloads/{id}: removes a finished row (the server refuses a running one).
        /// The row disappears when the "removed" event arrives. The saved file is kept.</summary>
        public Task RemoveDownloadAsync(string id, CancellationToken ct = default)
            => SendToCoreAsync(HttpMethod.Delete, $"/v1/downloads/{Uri.EscapeDataString(id)}", null, ct);

        /// <summary>GET /v1/health: whether ffmpeg and yt-dlp were found.</summary>
        public async Task<CoreHealth> GetHealthAsync(CancellationToken ct = default)
        {
            var text = await SendToCoreAsync(HttpMethod.Get, "/v1/health", null, ct);
            using var doc = JsonDocument.Parse(text);
            var root = doc.RootElement;
            static bool Found(JsonElement tools, string name) =>
                tools.TryGetProperty(name, out var t) && t.TryGetProperty("found", out var f) && f.ValueKind == JsonValueKind.True;
            var tools = root.TryGetProperty("tools", out var tl) ? tl : default;
            var version = root.TryGetProperty("version", out var v) ? v.GetString() ?? "" : "";
            return tools.ValueKind == JsonValueKind.Object
                ? new CoreHealth(Found(tools, "ffmpeg"), Found(tools, "yt-dlp"), Found(tools, "deno"), version)
                : new CoreHealth(false, false, false, version);
        }

        /// <summary>The server's own words for an error ({"error":{"message":...}}), else the exception's.</summary>
        public static string Describe(Exception ex)
        {
            if (ex is ApiException api)
            {
                try
                {
                    using var doc = JsonDocument.Parse(api.Body);
                    if (doc.RootElement.TryGetProperty("error", out var e) && e.TryGetProperty("message", out var m))
                        return m.GetString() ?? api.Message;
                }
                catch (JsonException) { }
            }
            return ex.Message;
        }



        //public async Task<DataModel> GetDataAsync()
        //{
        //    var response = await client.GetAsync("http://localhost:8080/api/data");
        //    response.EnsureSuccessStatusCode();

        //    var json = await response.Content.ReadAsStringAsync();
        //    var data = JsonSerializer.Deserialize<DataModel>(json, new JsonSerializerOptions
        //    {
        //        PropertyNameCaseInsensitive = true
        //    });

        //    return data;
        //}
        //public async Task<List<FileRecord>> GetFilesDataAsync()
        //{
        //    var response = await client.GetAsync("http://localhost:8080/api/files");
        //    response.EnsureSuccessStatusCode();

        //    var json = await response.Content.ReadAsStringAsync();
        //    var data = JsonSerializer.Deserialize<List<FileRecord>>(json, new JsonSerializerOptions
        //    {
        //        PropertyNameCaseInsensitive = true
        //    });

        //    return data;
        //}

        //// Source Folder APIs
        //public async Task<List<SourceRecord>> GetSourceFoldersAsync()
        //{
        //    var response = await client.GetAsync("http://localhost:8080/api/sources");
        //    response.EnsureSuccessStatusCode();

        //    var json = await response.Content.ReadAsStringAsync();
        //    var data = JsonSerializer.Deserialize<List<SourceRecord>>(json, new JsonSerializerOptions
        //    {
        //        PropertyNameCaseInsensitive = true
        //    });

        //    return data;
        //}
        //public async Task<SourceRecord> InsertSourceFolderAsync(string path)
        //{
        //    var body = new { Path = path };
        //    var json = JsonSerializer.Serialize(body);
        //    var content = new StringContent(json, Encoding.UTF8, "application/json");

        //    var response = await client.PostAsync("http://localhost:8080/api/sources", content);

        //    if (!response.IsSuccessStatusCode)
        //    {
        //        var errorBody = await response.Content.ReadAsStringAsync();
        //        throw new ApiException((int)response.StatusCode, errorBody);
        //    }

        //    var result = await response.Content.ReadAsStringAsync();
        //    var wrapper = JsonSerializer.Deserialize<IdResponse>(result, new JsonSerializerOptions
        //    {
        //        PropertyNameCaseInsensitive = true
        //    });

        //    return new SourceRecord
        //    {
        //        Id = wrapper!.Id,
        //        Path = path
        //    };
        //}
        //public async Task DeleteSourceFolderAsync(string path)
        //{
        //    var json = JsonSerializer.Serialize(new { Path = path });

        //    var request = new HttpRequestMessage(HttpMethod.Delete, "http://localhost:8080/api/sources")
        //    {
        //        Content = new StringContent(json, Encoding.UTF8, "application/json")
        //    };

        //    var response = await client.SendAsync(request);

        //    if (!response.IsSuccessStatusCode)
        //    {
        //        var errorBody = await response.Content.ReadAsStringAsync();
        //        throw new ApiException((int)response.StatusCode, errorBody);
        //    }
        //}
        //public async Task UpdateSourceFolderAsync(string path,long id)
        //{
        //    var body = new { Id = id, Path = path };
        //    var json = JsonSerializer.Serialize(body);
        //    var content = new StringContent(json, Encoding.UTF8, "application/json");

        //    var response = await client.PutAsync($"http://localhost:8080/api/sources/{id}", content);

        //    if (!response.IsSuccessStatusCode)
        //    {
        //        var errorBody = await response.Content.ReadAsStringAsync();
        //        throw new ApiException((int)response.StatusCode, errorBody);
        //    }

        //    var result = await response.Content.ReadAsStringAsync();
        //    var wrapper = JsonSerializer.Deserialize<IdResponse>(result, new JsonSerializerOptions
        //    {
        //        PropertyNameCaseInsensitive = true
        //    });
        //}
        //// Categories APIs
        //public async Task<List<CategoryRecord>> GetCategoriesAsync()
        //{
        //    var response = await client.GetAsync("http://localhost:8080/api/categories");
        //    response.EnsureSuccessStatusCode();

        //    var json = await response.Content.ReadAsStringAsync();
        //    var data = JsonSerializer.Deserialize<List<CategoryRecord>>(json, new JsonSerializerOptions
        //    {
        //        PropertyNameCaseInsensitive = true
        //    });

        //    return data;
        //}


        private class IdResponse
        {
            public long Id { get; set; }
        }
        public class SuccessResponse
        {
            public string message { get; set; }
        }


    }
}
