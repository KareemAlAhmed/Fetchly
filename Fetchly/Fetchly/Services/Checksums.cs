using System;
using System.Buffers;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Security.Cryptography;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    /// <summary>One checksum of a file: "SHA-256" and its lowercase hex value.</summary>
    public sealed record Checksum(string Algorithm, string Hex);

    /// <summary>
    /// File checksums, to compare with the one a download page publishes. The file is read
    /// once for all four kinds, since the page may give any of them.
    /// </summary>
    public static partial class Checksums
    {
        public static readonly string[] Algorithms = { "MD5", "SHA-1", "SHA-256", "SHA-512" };

        private static readonly Dictionary<int, string> ByHexLength = new() { [32] = "MD5", [40] = "SHA-1", [64] = "SHA-256", [128] = "SHA-512" };

        /// <summary>Reads the file and returns its MD5, SHA-1, SHA-256 and SHA-512. progress gets 0..1.</summary>
        public static Task<IReadOnlyList<Checksum>> ComputeAsync(string path, IProgress<double>? progress, CancellationToken ct)
            => Task.Run<IReadOnlyList<Checksum>>(() =>
            {
                var names = new[] { HashAlgorithmName.MD5, HashAlgorithmName.SHA1, HashAlgorithmName.SHA256, HashAlgorithmName.SHA512 };
                var hashes = names.Select(IncrementalHash.CreateHash).ToArray();
                try
                {
                    using var fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete,
                                                  1 << 16, FileOptions.SequentialScan);
                    var total = Math.Max(fs.Length, 1);
                    var buf = ArrayPool<byte>.Shared.Rent(4 << 20);
                    try
                    {
                        long done = 0, lastShown = -1;
                        int n;
                        while ((n = fs.Read(buf, 0, buf.Length)) > 0)
                        {
                            ct.ThrowIfCancellationRequested();
                            var block = new ReadOnlyMemory<byte>(buf, 0, n);
                            // The four run side by side: the slowest one, not their sum, sets the pace.
                            Parallel.ForEach(hashes, h => h.AppendData(block.Span));
                            done += n;
                            var pct = done * 100 / total;
                            if (pct != lastShown) { lastShown = pct; progress?.Report((double)done / total); }
                        }
                    }
                    finally { ArrayPool<byte>.Shared.Return(buf); }
                    return Algorithms.Zip(hashes, (a, h) => new Checksum(a, Convert.ToHexStringLower(h.GetHashAndReset()))).ToList();
                }
                finally
                {
                    foreach (var h in hashes) h.Dispose();
                }
            }, ct);

        /// <summary>
        /// The checksum in what was pasted from a page, as lowercase hex, or null with what is wrong.
        /// Takes plain hex (any case, spaces or colons between pairs), "SHA256: …", "hash  filename"
        /// lines (sha256sum's output), and Base64 ("sha256-…", as in web pages' integrity attributes).
        /// </summary>
        public static (string? Hex, string? Problem) ParseExpected(string text)
        {
            text = (text ?? "").Trim();
            if (text.Length == 0) return (null, null);

            // A word that is all hex ("<hash>  file.iso", "SHA256:<hash>", "sha256=<hash>").
            foreach (var word in Regex.Split(text, @"[\s,;()\[\]""'*]+"))
            {
                var w = word;
                var cut = w.LastIndexOfAny(new[] { ':', '=' });
                if (cut >= 0 && cut < w.Length - 1 && w[(cut + 1)..].All(Uri.IsHexDigit)) w = w[(cut + 1)..];
                if (w.All(Uri.IsHexDigit) && ByHexLength.ContainsKey(w.Length)) return (w.ToLowerInvariant(), null);
            }

            // Hex in groups ("AB:CD:EF…", "abcd efgh …"), as some pages and tools show it.
            foreach (Match m in HexRun().Matches(text))
            {
                var hex = new string(m.Value.Where(Uri.IsHexDigit).ToArray()).ToLowerInvariant();
                if (ByHexLength.ContainsKey(hex.Length)) return (hex, null);
            }

            // Base64, e.g. "sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=".
            foreach (Match m in Base64Run().Matches(text))
            {
                try
                {
                    var bytes = Convert.FromBase64String(m.Value);
                    if (ByHexLength.ContainsKey(bytes.Length * 2)) return (Convert.ToHexStringLower(bytes), null);
                }
                catch (FormatException) { }
            }
            return (null, "That is not an MD5, SHA-1, SHA-256 or SHA-512 checksum. Paste the long string of letters and digits from the download page.");
        }

        /// <summary>The kind of checksum a hex value is, by its length ("SHA-256"), or null.</summary>
        public static string? KindOf(string hex) => ByHexLength.TryGetValue(hex.Length, out var a) ? a : null;

        // Hex digits, optionally in pairs or groups separated by ':' '-' or single spaces.
        [GeneratedRegex(@"[0-9A-Fa-f]{2}(?:[:\- ]?[0-9A-Fa-f]{2}){15,}")]
        private static partial Regex HexRun();

        [GeneratedRegex(@"[A-Za-z0-9+/]{22,}={0,2}")]
        private static partial Regex Base64Run();
    }
}
