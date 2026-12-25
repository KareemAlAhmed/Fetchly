using Fetchly.Models;
using System;
using System.Collections.Generic;
using System.Linq;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    public sealed class DownloadManager : IDisposable
    {
        private static readonly JsonSerializerOptions Json = new() { PropertyNameCaseInsensitive = true };

        private readonly Func<Task<CoreInfo>> _getCore;
        private readonly Action<Action> _post;
        private readonly object _lock = new();
        private readonly Dictionary<string, DownloadJobInfo> _jobs = new();
        private CancellationTokenSource? _cts;
        private Task? _loop;

        /// <param name="getCore">Returns where the server listens (and starts it if needed), e.g. <c>ApiService.GetCoreAsync</c>.
        /// It is called again on every reconnect, so a restarted server on a new port is found.</param>
        /// <param name="post">Runs an action on the UI thread, e.g. <c>a =&gt; Dispatcher.UIThread.Post(a)</c>.
        /// Every event below is raised through it.</param>
        public DownloadManager(Func<Task<CoreInfo>> getCore, Action<Action> post)
        {
            _getCore = getCore;
            _post = post;
        }

        /// <summary>A download was added or changed (its state, progress, speed...). Raised on the UI thread.</summary>
        public event Action<DownloadJobInfo>? JobChanged;

        /// <summary>A download was removed on the server (DELETE /v1/downloads/{id}).</summary>
        public event Action<string>? JobRemoved;

        /// <summary>The browser extension handed something over (a file, a page, links, a download).
        /// Scan it with <see cref="ApiService.ScanBrowserAsync"/>. Raised on the UI thread.</summary>
        public event Action<BrowserHandoff>? BrowserRequest;

        /// <summary>The queue list changed (one made, renamed, started, stopped, deleted). Raised on the UI thread.</summary>
        public event Action<IReadOnlyList<QueueInfo>>? QueuesChanged;

        private List<QueueInfo> _queues = new();

        /// <summary>The latest known queues, the main one first.</summary>
        public IReadOnlyList<QueueInfo> Queues
        {
            get { lock (_lock) return _queues.ToList(); }
        }

        /// <summary>True while the event stream is connected.</summary>
        public bool IsConnected { get; private set; }

        /// <summary>Why the last attempt to reach the engine failed (null once connected).</summary>
        public Exception? LastError { get; private set; }

        /// <summary>When the engine first became unreachable in the current run of failures (UTC).</summary>
        public DateTime? FailingSince { get; private set; }

        /// <summary>The latest known state of every download.</summary>
        public IReadOnlyList<DownloadJobInfo> Jobs
        {
            get { lock (_lock) return _jobs.Values.ToList(); }
        }

        /// <summary>Starts the background listener (and, through getCore, the server). Safe to call twice.</summary>
        public void Start()
        {
            lock (_lock)
            {
                if (_loop != null) return;
                _cts = new CancellationTokenSource();
                var ct = _cts.Token;
                _loop = Task.Run(() => RunAsync(ct));
            }
        }

        /// <summary>Adds a download you just started, so it shows in the list at once instead of
        /// when its first event arrives.</summary>
        public void Track(DownloadJobInfo job) => Apply(job, authoritative: false); // events may already have moved it on

        public void Dispose()
        {
            CancellationTokenSource? cts;
            Task? loop;
            lock (_lock)
            {
                cts = _cts;
                loop = _loop;
                _cts = null;
                _loop = null;
            }
            cts?.Cancel();
            try { loop?.Wait(TimeSpan.FromSeconds(3)); } catch (Exception) { }
            cts?.Dispose();
            IsConnected = false;
        }

        private async Task RunAsync(CancellationToken ct)
        {
            var wait = TimeSpan.FromMilliseconds(500);
            while (!ct.IsCancellationRequested)
            {
                try
                {
                    var core = await _getCore();
                    await foreach (var ev in EventStream.ReadAsync(core, ct))
                    {
                        IsConnected = true;
                        LastError = null;
                        FailingSince = null;
                        wait = TimeSpan.FromMilliseconds(500);
                        Handle(ev);
                    }
                }
                catch (OperationCanceledException) when (ct.IsCancellationRequested) { break; }
                catch (ObjectDisposedException) { break; }          // the server was shut down for good
                catch (Exception ex)
                {
                    // Not up yet, or the connection dropped: try again. Kept so the window can say why.
                    LastError = ex;
                    FailingSince ??= DateTime.UtcNow;
                }

                IsConnected = false;
                try { await Task.Delay(wait, ct); } catch (OperationCanceledException) { break; }
                wait = TimeSpan.FromSeconds(Math.Min(wait.TotalSeconds * 2, 5));
            }
            IsConnected = false;
        }

        private void Handle(SseEvent ev)
        {
            try
            {
                switch (ev.Name)
                {
                    case "snapshot":
                        var snap = JsonSerializer.Deserialize<SnapshotDto>(ev.Data, Json);
                        ApplySnapshot(snap?.Downloads ?? new List<DownloadJobInfo>());
                        if (snap?.Queues != null) ApplyQueues(snap.Queues);
                        break;
                    case "queues":
                        var qs = JsonSerializer.Deserialize<SnapshotDto>(ev.Data, Json);
                        if (qs?.Queues != null) ApplyQueues(qs.Queues);
                        break;
                    case "job":
                    case "progress":
                        var job = JsonSerializer.Deserialize<DownloadJobInfo>(ev.Data, Json);
                        if (job != null && job.Id.Length > 0) Apply(job, authoritative: ev.Name == "job");
                        break;
                    case "removed":
                        var rm = JsonSerializer.Deserialize<RemovedDto>(ev.Data, Json);
                        if (rm != null) Remove(rm.Id);
                        break;
                    case "browser":
                        var h = JsonSerializer.Deserialize<BrowserHandoff>(ev.Data, Json);
                        if (h != null && h.Id.Length > 0) _post(() => BrowserRequest?.Invoke(h));
                        break;
                }
            }
            catch (JsonException) { /* ignore a malformed event */ }
        }

        private void Apply(DownloadJobInfo job, bool authoritative)
        {
            lock (_lock)
            {
                // Only "job" events and snapshots change the state. A late "progress" event (published a
                // moment after the download completed or was paused) must not bring it back to "running".
                // A paused or failed download does run again, but that arrives as a "job" event.
                if (!authoritative && _jobs.TryGetValue(job.Id, out var old) && old.State != "running" && job.State != old.State)
                    return;
                _jobs[job.Id] = job;
            }
            _post(() => JobChanged?.Invoke(job));
        }

        private void ApplySnapshot(List<DownloadJobInfo> fromServer)
        {
            var ids = fromServer.Select(j => j.Id).ToHashSet();
            List<DownloadJobInfo> lost;
            lock (_lock)
            {
                // Downloads we still think are running but a (re)started server has never heard of
                // were lost with it: mark them failed instead of leaving them frozen.
                lost = _jobs.Values.Where(j => j.IsActive && !ids.Contains(j.Id)).ToList();
            }
            foreach (var j in fromServer) Apply(j, authoritative: true);
            foreach (var j in lost)
            {
                j.State = "failed";
                j.Speed = 0;
                j.EtaSeconds = -1;
                j.Error = new JobError { Code = "core_restarted", Message = "The download service restarted, so this download was lost." };
                Apply(j, authoritative: true);
            }
        }

        private void ApplyQueues(List<QueueInfo> queues)
        {
            lock (_lock) _queues = queues;
            _post(() => QueuesChanged?.Invoke(queues));
        }

        private void Remove(string id)
        {
            bool had;
            lock (_lock) had = _jobs.Remove(id);
            if (had) _post(() => JobRemoved?.Invoke(id));
        }

        private sealed class SnapshotDto
        {
            [JsonPropertyName("downloads")] public List<DownloadJobInfo>? Downloads { get; set; }
            [JsonPropertyName("queues")] public List<QueueInfo>? Queues { get; set; }
        }

        private sealed class RemovedDto
        {
            [JsonPropertyName("id")] public string Id { get; set; } = "";
        }
    }

    /// <summary>What the browser extension handed over ("browser" event).</summary>
    public sealed class BrowserHandoff
    {
        [JsonPropertyName("id")] public string Id { get; set; } = "";
        /// <summary>The page (or the file, for a download from no page).</summary>
        [JsonPropertyName("url")] public string Url { get; set; } = "";
        [JsonPropertyName("title")] public string Title { get; set; } = "";
        /// <summary>media, page, links or download.</summary>
        [JsonPropertyName("kind")] public string Kind { get; set; } = "";
    }
}
