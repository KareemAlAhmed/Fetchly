using System;
using System.Collections.Generic;
using System.IO;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Runtime.CompilerServices;
using System.Text;
using System.Threading;

namespace Fetchly.Services
{
    public readonly record struct SseEvent(string Name, string Data);
    public static class EventStream
    {
        // One client for all streams. The stream never ends by itself, so no overall timeout.
        private static readonly HttpClient Http = new() { Timeout = Timeout.InfiniteTimeSpan };

        /// <summary>The server sends a ": ping" line every 15 s; if nothing arrives for this long, the connection is dead.</summary>
        public static readonly TimeSpan IdleTimeout = TimeSpan.FromSeconds(45);

        /// <summary>Connects to GET /v1/events and yields events until the connection ends or <paramref name="ct"/> is cancelled.
        /// Throws if it cannot connect or the connection drops (the caller reconnects).</summary>
        public static async IAsyncEnumerable<SseEvent> ReadAsync(CoreInfo core, [EnumeratorCancellation] CancellationToken ct = default)
        {
            using var req = new HttpRequestMessage(HttpMethod.Get, $"http://127.0.0.1:{core.Port}/v1/events");
            req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", core.Token);
            using var resp = await Http.SendAsync(req, HttpCompletionOption.ResponseHeadersRead, ct);
            resp.EnsureSuccessStatusCode();

            using var stream = await resp.Content.ReadAsStreamAsync(ct);
            using var reader = new StreamReader(stream, Encoding.UTF8);
            await foreach (var ev in ParseAsync(reader, IdleTimeout, ct))
                yield return ev;
        }

        /// <summary>Parses the SSE text format. Separate from the HTTP part so it can be tested on its own.</summary>
        public static async IAsyncEnumerable<SseEvent> ParseAsync(TextReader reader, TimeSpan idleTimeout, [EnumeratorCancellation] CancellationToken ct = default)
        {
            string? name = null;
            var data = new StringBuilder();
            while (true)
            {
                string? line;
                using (var idle = CancellationTokenSource.CreateLinkedTokenSource(ct))
                {
                    idle.CancelAfter(idleTimeout);
                    try
                    {
                        line = await reader.ReadLineAsync(idle.Token);
                    }
                    catch (OperationCanceledException) when (!ct.IsCancellationRequested)
                    {
                        throw new IOException("The event stream went quiet.");
                    }
                }
                if (line == null) yield break;                 // the server closed the stream

                if (line.Length == 0)                          // a blank line ends one event
                {
                    if (name != null) yield return new SseEvent(name, data.ToString());
                    name = null;
                    data.Clear();
                }
                else if (line[0] == ':')
                {
                    // comment / heartbeat
                }
                else if (line.StartsWith("event:", StringComparison.Ordinal))
                {
                    name = line.Substring(6).TrimStart();
                }
                else if (line.StartsWith("data:", StringComparison.Ordinal))
                {
                    if (data.Length > 0) data.Append('\n');
                    data.Append(line.Substring(5).TrimStart());
                }
                // "id:" and anything else is ignored
            }
        }
    }
}
