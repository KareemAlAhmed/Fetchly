using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    /// <summary>What a download can be turned into.</summary>
    public enum ConvertTarget { Mp3, M4a, Mp4 }

    /// <summary>A file's streams, as ffmpeg reads them.</summary>
    public sealed record MediaInfo(TimeSpan Duration, string? VideoCodec, string? AudioCodec)
    {
        public bool HasVideo => VideoCodec != null;
        public bool HasAudio => AudioCodec != null;
    }

    /// <summary>
    /// Converts a finished download with the bundled ffmpeg, like XDM's converter: to MP3, to M4A
    /// (copied without loss when the sound is AAC already), or to an MP4 that plays everywhere
    /// (H.264 + AAC; only the container changes when the streams are those already). The new file
    /// goes next to the old one, which is kept.
    /// </summary>
    public static partial class Converter
    {
        /// <summary>The ffmpeg shipped with Fetchly; null when it is missing.</summary>
        public static string? Ffmpeg()
        {
            var p = Path.Combine(AppContext.BaseDirectory, "core", "ffmpeg.exe");
            return File.Exists(p) ? p : null;
        }

        public static string Extension(ConvertTarget t) => t switch
        {
            ConvertTarget.Mp3 => ".mp3",
            ConvertTarget.M4a => ".m4a",
            _ => ".mp4",
        };

        [GeneratedRegex(@"Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)")]
        private static partial Regex DurationRe();
        [GeneratedRegex(@"Stream #\S+.*?: (Video|Audio): (\w+)")]
        private static partial Regex StreamRe();

        /// <summary>Reads the file's length and first video and sound codecs ("ffmpeg -i").</summary>
        public static async Task<MediaInfo> ProbeAsync(string ffmpeg, string input, CancellationToken ct)
        {
            var psi = Start(ffmpeg, "-hide_banner", "-i", input);
            using var p = Process.Start(psi) ?? throw new InvalidOperationException("ffmpeg did not start.");
            var err = await p.StandardError.ReadToEndAsync(ct);
            await p.WaitForExitAsync(ct);   // exits with an error (no output given): only the header is wanted
            var d = DurationRe().Match(err);
            var duration = d.Success
                ? TimeSpan.FromHours(int.Parse(d.Groups[1].Value)) + TimeSpan.FromMinutes(int.Parse(d.Groups[2].Value))
                  + TimeSpan.FromSeconds(double.Parse(d.Groups[3].Value, CultureInfo.InvariantCulture))
                : TimeSpan.Zero;
            string? video = null, audio = null;
            foreach (Match m in StreamRe().Matches(err))
            {
                var codec = m.Groups[2].Value.ToLowerInvariant();
                if (m.Groups[1].Value == "Video" && video == null && codec is not ("mjpeg" or "png")) video = codec;   // cover art is not a video
                if (m.Groups[1].Value == "Audio" && audio == null) audio = codec;
            }
            if (video == null && audio == null) throw new InvalidOperationException("ffmpeg found no sound or picture in this file.");
            return new MediaInfo(duration, video, audio);
        }

        /// <summary>The ffmpeg options for turning a file like info into target.</summary>
        public static List<string> Options(MediaInfo info, ConvertTarget target) => target switch
        {
            // VBR around 190 kbps: what most music players and phones expect.
            ConvertTarget.Mp3 => new() { "-vn", "-map", "0:a:0", "-c:a", "libmp3lame", "-q:a", "2" },
            ConvertTarget.M4a => info.AudioCodec == "aac"
                ? new() { "-vn", "-map", "0:a:0", "-c:a", "copy" }
                : new() { "-vn", "-map", "0:a:0", "-c:a", "aac", "-b:a", "192k" },
            _ when info.VideoCodec == "h264" && (info.AudioCodec is null or "aac")
                => new() { "-map", "0:v:0", "-map", "0:a:0?", "-c", "copy", "-movflags", "+faststart" },
            _ => new() { "-map", "0:v:0", "-map", "0:a:0?", "-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-pix_fmt", "yuv420p",
                         "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart" },
        };

        /// <summary>A path for the result: the input's name with the new extension, numbered if taken.</summary>
        public static string OutputPath(string input, ConvertTarget target)
        {
            var dir = Path.GetDirectoryName(input) ?? ".";
            var name = Path.GetFileNameWithoutExtension(input);
            var ext = Extension(target);
            var path = Path.Combine(dir, name + ext);
            for (var n = 1; File.Exists(path) || string.Equals(path, input, StringComparison.OrdinalIgnoreCase); n++)
                path = Path.Combine(dir, $"{name} ({n}){ext}");
            return path;
        }

        /// <summary>
        /// Converts input into output, reporting 0–100. Cancelling stops ffmpeg (the process this
        /// started) and deletes the unfinished file. Throws with ffmpeg's last words when it fails.
        /// </summary>
        public static async Task ConvertAsync(string ffmpeg, string input, string output, MediaInfo info, ConvertTarget target,
            IProgress<double> progress, CancellationToken ct)
        {
            var args = new List<string> { "-hide_banner", "-nostdin", "-y", "-i", input };
            args.AddRange(Options(info, target));
            args.AddRange(new[] { "-progress", "pipe:1", "-nostats", output });
            using var p = Process.Start(Start(ffmpeg, args.ToArray())) ?? throw new InvalidOperationException("ffmpeg did not start.");
            var errTail = new Queue<string>();
            var errPump = Task.Run(async () =>
            {
                while (await p.StandardError.ReadLineAsync() is { } line)
                {
                    errTail.Enqueue(line);
                    if (errTail.Count > 6) errTail.Dequeue();
                }
            });
            try
            {
                while (await p.StandardOutput.ReadLineAsync(ct) is { } line)
                {
                    // "out_time_us=12345678" every half second or so.
                    if (line.StartsWith("out_time_us=", StringComparison.Ordinal) && info.Duration > TimeSpan.Zero
                        && long.TryParse(line.AsSpan(12), out var us) && us > 0)
                        progress.Report(Math.Min(99.9, us / 10.0 / info.Duration.TotalMilliseconds));
                }
                await p.WaitForExitAsync(ct);
                await errPump;
            }
            catch (OperationCanceledException)
            {
                try { p.Kill(entireProcessTree: true); } catch { }
                try { await p.WaitForExitAsync(CancellationToken.None); } catch { }
                TryDelete(output);
                throw;
            }
            if (p.ExitCode != 0)
            {
                TryDelete(output);
                var why = string.Join(" ", errTail).Trim();
                throw new InvalidOperationException("The conversion failed" + (why.Length > 0 ? ": " + why : "."));
            }
            progress.Report(100);
        }

        private static ProcessStartInfo Start(string ffmpeg, params string[] args)
        {
            var psi = new ProcessStartInfo(ffmpeg)
            {
                UseShellExecute = false, CreateNoWindow = true,
                RedirectStandardError = true, RedirectStandardOutput = true,
            };
            foreach (var a in args) psi.ArgumentList.Add(a);
            return psi;
        }

        private static void TryDelete(string path)
        {
            try { if (File.Exists(path)) File.Delete(path); } catch { }
        }
    }
}
