using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;

namespace Fetchly.Services
{
    /// <summary>
    /// The links of a batch download: a numbered address ("photo_*.jpg" from 1 to 40, or a to z),
    /// or a pasted list. Like XDM's batch download.
    /// </summary>
    public static class BatchLinks
    {
        /// <summary>The most links one batch may add.</summary>
        public const int Max = 1000;

        /// <summary>
        /// Expands pattern, whose single * stands for each number (or letter) from from to to.
        /// digits pads numbers with zeros to that many digits (0 = as they are; "007" as from
        /// sets it too). Returns the links, or an error to show.
        /// </summary>
        public static (List<string> Links, string? Error) Expand(string pattern, string from, string to, int digits)
        {
            pattern = pattern.Trim();
            from = from.Trim();
            to = to.Trim();
            var links = new List<string>();
            if (pattern.Length == 0) return (links, null);
            if (pattern.Count(c => c == '*') != 1)
                return (links, "Put one * in the address where the number or letter goes, e.g. https://example.com/img_*.jpg");
            if (!IsHttp(pattern.Replace("*", "1")))
                return (links, "The address must start with http:// or https://");

            if (long.TryParse(from, NumberStyles.None, CultureInfo.InvariantCulture, out var a) &&
                long.TryParse(to, NumberStyles.None, CultureInfo.InvariantCulture, out var b))
            {
                if (digits == 0 && from.Length > 1 && from.StartsWith('0')) digits = from.Length;   // "007" means 3 digits
                var step = a <= b ? 1 : -1;
                if (Math.Abs(b - a) + 1 > Max) return (links, $"That is more than {Max} links. Split it into smaller batches.");
                for (var n = a; ; n += step)
                {
                    links.Add(pattern.Replace("*", n.ToString(CultureInfo.InvariantCulture).PadLeft(digits, '0')));
                    if (n == b) break;
                }
                return (links, null);
            }
            if (from.Length == 1 && to.Length == 1 && char.IsAsciiLetter(from[0]) && char.IsAsciiLetter(to[0])
                && char.IsUpper(from[0]) == char.IsUpper(to[0]))
            {
                var step = from[0] <= to[0] ? 1 : -1;
                for (var c = from[0]; ; c = (char)(c + step))
                {
                    links.Add(pattern.Replace("*", c.ToString()));
                    if (c == to[0]) break;
                }
                return (links, null);
            }
            if (from.Length == 0 || to.Length == 0) return (links, "Fill in From and To.");
            return (links, "From and To must both be numbers (1 to 40) or both letters (a to z).");
        }

        /// <summary>The http(s) links in pasted text (one per line, or separated by spaces), each once.</summary>
        public static (List<string> Links, string? Error) FromText(string text)
        {
            var links = text.Split((char[]?)null, StringSplitOptions.RemoveEmptyEntries)
                .Select(s => s.Trim().Trim('"', '\'', '<', '>', ','))
                .Where(IsHttp)
                .Distinct(StringComparer.Ordinal)
                .ToList();
            return links.Count > Max
                ? (links.Take(Max).ToList(), $"Only the first {Max} links are added; split the rest into another batch.")
                : (links, null);
        }

        /// <summary>Whether the link-bar text holds several links (then it opens as a batch).</summary>
        public static bool HasSeveral(string text) => FromText(text).Links.Count > 1;

        private static bool IsHttp(string s)
            => Uri.TryCreate(s, UriKind.Absolute, out var u) && (u.Scheme == Uri.UriSchemeHttp || u.Scheme == Uri.UriSchemeHttps)
               && !string.IsNullOrEmpty(u.Host);
    }
}
