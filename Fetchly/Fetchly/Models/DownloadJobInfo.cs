using System;
using System.Collections.Generic;
using System.Globalization;
using System.Text;
using System.Text.Json.Serialization;

namespace Fetchly.Models
{
    public sealed class JobError
    {
        [JsonPropertyName("code")] public string Code { get; set; } = "";
        [JsonPropertyName("message")] public string Message { get; set; } = "";
    }

    /// <summary>
    /// One download as the server reports it: the answer of POST /v1/downloads, and the payload of the
    /// "job" and "progress" events. A new instance arrives with every update; treat it as a snapshot.
    /// </summary>
    public sealed class DownloadJobInfo
    {
        [JsonPropertyName("id")] public string Id { get; set; } = "";
        /// <summary>queued, running, paused, completed, failed or cancelled.</summary>
        [JsonPropertyName("state")] public string State { get; set; } = "";
        [JsonPropertyName("file_name")] public string FileName { get; set; } = "";
        /// <summary>video, audio or image; use it to pick the row icon.</summary>
        [JsonPropertyName("kind")] public string Kind { get; set; } = "";
        [JsonPropertyName("out_dir")] public string OutDir { get; set; } = "";
        /// <summary>Full path of the saved file (set once completed).</summary>
        [JsonPropertyName("output")] public string? Output { get; set; }
        /// <summary>The page the file came from, without its query (for the "downloaded from the internet" mark).</summary>
        [JsonPropertyName("page")] public string? Page { get; set; }
        [JsonPropertyName("size")] public long Size { get; set; }
        /// <summary>Paused until the schedule starts the queue ("Download later", or stopped by the schedule).</summary>
        [JsonPropertyName("later")] public bool Later { get; set; }
        /// <summary>Set while it waits to start (queued, or later): the earliest starts first. POST .../move changes it.</summary>
        [JsonPropertyName("queued_at")] public DateTimeOffset? QueuedAt { get; set; }
        /// <summary>The queue it belongs to ("main" for the built-in one).</summary>
        [JsonPropertyName("queue")] public string Queue { get; set; } = QueueInfo.MainId;
        [JsonPropertyName("role")] public string? Role { get; set; }
        [JsonPropertyName("part")] public int Part { get; set; }
        [JsonPropertyName("parts")] public int Parts { get; set; }
        [JsonPropertyName("percent")] public double Percent { get; set; }
        /// <summary>True when the total size is unknown: show a busy bar instead of a percentage.</summary>
        [JsonPropertyName("indeterminate")] public bool Indeterminate { get; set; }
        [JsonPropertyName("overall_done")] public long OverallDone { get; set; }
        /// <summary>0 when unknown.</summary>
        [JsonPropertyName("overall_total")] public long OverallTotal { get; set; }
        /// <summary>OverallTotal is an estimate (a stream sized from its length while it downloads).</summary>
        [JsonPropertyName("total_estimated")] public bool TotalEstimated { get; set; }
        /// <summary>Bytes per second.</summary>
        [JsonPropertyName("speed")] public double Speed { get; set; }
        /// <summary>-1 when unknown.</summary>
        [JsonPropertyName("eta_seconds")] public int EtaSeconds { get; set; } = -1;
        [JsonPropertyName("last_try")] public DateTimeOffset LastTry { get; set; }
        [JsonPropertyName("message")] public string? Message { get; set; }
        /// <summary>Why a running download is waiting, e.g. "The server is busy. Trying again in 30 s."</summary>
        [JsonPropertyName("notice")] public string? Notice { get; set; }
        /// <summary>Things the server decided for this download, e.g. "row 3 has no audio; adding row 8".</summary>
        [JsonPropertyName("notes")] public List<string>? Notes { get; set; }
        [JsonPropertyName("error")] public JobError? Error { get; set; }
        /// <summary>True when the server can continue it (paused or failed).</summary>
        [JsonPropertyName("can_resume")] public bool CanResume { get; set; }

        /// <summary>Running, or waiting in the queue to run.</summary>
        [JsonIgnore] public bool IsActive => State is "running" or "queued";
        [JsonIgnore] public bool IsFinished => State is "completed" or "failed" or "cancelled";

        // Ready-made texts for a row like the screenshot.

        /// <summary>"355.2 MB of 740 MB", or just "355.2 MB" when the total is unknown.</summary>
        [JsonIgnore]
        public string SizeText =>
            OverallTotal <= 0 ? FormatSize(OverallDone)
            : TotalEstimated ? $"{FormatSize(OverallDone)} of about {FormatSize(OverallTotal)}"
            : $"{FormatSize(OverallDone)} of {FormatSize(OverallTotal)}";

        /// <summary>"2.4 MB/s".</summary>
        [JsonIgnore]
        public string SpeedText => FormatSpeed(Speed);

        /// <summary>"2.4 MB/s", or "350 KB/s" below 1 MB/s (so a slow download does not read as stopped).</summary>
        public static string FormatSpeed(double bytesPerSecond)
        {
            var inv = CultureInfo.InvariantCulture;
            if (bytesPerSecond >= 1048576) return (bytesPerSecond / 1048576.0).ToString("0.0", inv) + " MB/s";
            if (bytesPerSecond >= 1024) return (bytesPerSecond / 1024.0).ToString("0", inv) + " KB/s";
            return bytesPerSecond > 0 ? "<1 KB/s" : "0 KB/s";
        }

        /// <summary>"45s", "2m 05s", "1h 03m"; "—" when unknown.</summary>
        [JsonIgnore]
        public string EtaText
        {
            get
            {
                if (EtaSeconds < 0) return "—";
                var t = TimeSpan.FromSeconds(EtaSeconds);
                if (t.TotalHours >= 1) return $"{(int)t.TotalHours}h {t.Minutes:00}m";
                if (t.TotalMinutes >= 1) return $"{t.Minutes}m {t.Seconds:00}s";
                return $"{t.Seconds}s";
            }
        }

        /// <summary>"Oct 17, 2026, 09:56 PM" in local time.</summary>
        [JsonIgnore]
        public string LastTryText =>
            LastTry == default ? "" : LastTry.ToLocalTime().ToString("MMM d, yyyy, hh:mm tt", CultureInfo.InvariantCulture);

        /// <summary>"Downloading · 48%", "Completed", "Failed", "Cancelled".</summary>
        [JsonIgnore]
        public string StatusText => State switch
        {
            "running" => Indeterminate ? "Downloading" : $"Downloading · {Percent.ToString("0", CultureInfo.InvariantCulture)}%",
            "completed" => "Completed",
            "failed" => "Failed",
            "cancelled" => "Cancelled",
            "paused" => Later ? "Waiting for the schedule" : "Paused",
            "queued" => "Queued",
            _ => State,
        };

        public static string FormatSize(long bytes)
        {
            var inv = CultureInfo.InvariantCulture;
            double mb = bytes / 1048576.0;
            if (mb >= 1024) return (mb / 1024).ToString("0.#", inv) + " GB";
            if (mb >= 1) return mb.ToString("0.#", inv) + " MB";
            return (bytes / 1024.0).ToString("0", inv) + " KB";
        }
        [JsonIgnore] public double Progress => State == "completed" ? 100 : Percent;

        [JsonIgnore] public bool HasLastTry => LastTry != default;
    }
}
