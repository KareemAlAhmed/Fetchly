using System;
using System.Globalization;
using System.Linq;

namespace Fetchly.Services
{
    /// <summary>What to do once every download has finished.</summary>
    public enum WhenDoneAction { Nothing, Sleep, ShutDown, CloseFetchly }

    /// <summary>
    /// The user's schedule: on chosen days the queue starts at Start, and stops at Stop if one is
    /// set (a Stop at or before Start means the next morning). Times are local, "HH:mm".
    /// </summary>
    public sealed record Schedule
    {
        public bool On { get; init; }
        public string Start { get; init; } = "02:00";
        public string? Stop { get; init; } = "08:00";
        /// <summary>Days the queue starts, Sunday = bit 0 … Saturday = bit 6 (DayOfWeek). All by default.</summary>
        public int Days { get; init; } = 0x7F;
        /// <summary>Armed when the schedule starts the queue: what to do once those downloads finish.</summary>
        public WhenDoneAction AfterRun { get; init; } = WhenDoneAction.Nothing;

        public static bool TryParseTime(string? s, out TimeSpan t)
            => TimeSpan.TryParseExact(s?.Trim(), new[] { @"h\:mm", @"hh\:mm" }, CultureInfo.InvariantCulture, out t)
               && t >= TimeSpan.Zero && t < TimeSpan.FromDays(1);

        public bool HasStop => TryParseTime(Stop, out _);
        public bool RunsOn(DayOfWeek d) => (Days & (1 << (int)d)) != 0;

        /// <summary>How long a run lasts; null without a stop time.</summary>
        public TimeSpan? Length
        {
            get
            {
                if (!TryParseTime(Start, out var a) || !TryParseTime(Stop, out var b)) return null;
                var len = b - a;
                return len > TimeSpan.Zero ? len : len + TimeSpan.FromDays(1);
            }
        }

        /// <summary>The start of the run that is on at now, if one is (looking back a week).</summary>
        public DateTime? RunningSince(DateTime now)
        {
            if (!On || !TryParseTime(Start, out var start)) return null;
            for (var day = 0; day <= 7; day++)
            {
                var t = now.Date.AddDays(-day) + start;
                if (t > now || !RunsOn(t.DayOfWeek)) continue;
                // The latest start before now decides: inside its run, or not at all.
                // Without a stop time the run counts as on for the rest of its day, so opening the
                // app later that day still starts it.
                var end = Length is { } len ? t + len : t.Date.AddDays(1);
                return now >= end ? null : t;
            }
            return null;
        }

        /// <summary>The next start after now; null when off or no day is chosen.</summary>
        public DateTime? NextStart(DateTime now)
        {
            if (!On || !TryParseTime(Start, out var start)) return null;
            for (var day = 0; day <= 7; day++)
            {
                var t = now.Date.AddDays(day) + start;
                if (t > now && RunsOn(t.DayOfWeek)) return t;
            }
            return null;
        }
    }

    /// <summary>
    /// Decides, each time it is asked, whether the schedule starts or stops the queue now. It
    /// remembers the run it started, so a stop only ends a run the schedule began, and a start is
    /// not repeated within one run. When the app opens inside a run (the PC was off at the start
    /// time), the run starts then.
    /// </summary>
    public sealed class ScheduleClock
    {
        private DateTime? _run;   // start of the run the schedule began, while it lasts

        public enum Step { None, Start, Stop }

        public Step Tick(Schedule s, DateTime now)
        {
            var since = s.RunningSince(now);
            if (since is { } t && _run != t)
            {
                _run = t;
                return Step.Start;
            }
            if (since == null && _run is { } r)
            {
                _run = null;
                // Ended by its stop time (not by the schedule being turned off or changed).
                return s.On && s.Length is { } len && now >= r + len ? Step.Stop : Step.None;
            }
            return Step.None;
        }

        /// <summary>"Starts today at 02:00", "Runs until 08:00", or "" when off.</summary>
        public static string Describe(Schedule s, DateTime now)
        {
            if (!s.On) return "";
            if (s.RunningSince(now) is { } since)
                return s.Length is { } len ? $"Schedule on until {(since + len):HH:mm}" : "Schedule on";
            if (s.NextStart(now) is not { } next) return "Schedule: no day chosen";
            var day = next.Date == now.Date ? "today" : next.Date == now.Date.AddDays(1) ? "tomorrow" : next.ToString("dddd", CultureInfo.CurrentCulture);
            return $"Schedule starts {day} at {next:HH:mm}";
        }

        public static string Label(WhenDoneAction a) => a switch
        {
            WhenDoneAction.Sleep => "Sleep",
            WhenDoneAction.ShutDown => "Shut down",
            WhenDoneAction.CloseFetchly => "Close Fetchly",
            _ => "Do nothing",
        };

        public static readonly WhenDoneAction[] All = Enum.GetValues<WhenDoneAction>().ToArray();
    }
}
