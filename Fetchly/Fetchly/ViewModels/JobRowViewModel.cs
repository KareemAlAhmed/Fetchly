using Avalonia.Media;
using Avalonia.Media.Immutable;
using CommunityToolkit.Mvvm.ComponentModel;
using Fetchly.Controls;
using Fetchly.Models;
using System;
using System.Collections.Generic;
using System.Globalization;

namespace Fetchly.ViewModels;

/// <summary>One step of a download, for the detail pane ("Video · done", "Audio · downloading").</summary>
public sealed record JobStep(string Label, string State)
{
    public bool IsDone => State == "done";
    public bool IsActive => State == "downloading";
    public bool IsFailed => State is "failed" or "cancelled";
}

/// <summary>
/// One row of the download list. The server sends a fresh <see cref="DownloadJobInfo"/> with every
/// update; <see cref="Update"/> copies it in, and the generated setters only notify when a value changed,
/// so a progress event repaints a few texts and the bar, nothing else.
/// </summary>
public partial class JobRowViewModel : ObservableObject
{
    private static readonly CultureInfo Inv = CultureInfo.InvariantCulture;

    // Mid-tone tints that read on both the light and the dark surface (icons only, never text).
    private static readonly IBrush VideoTint = new ImmutableSolidColorBrush(Color.Parse("#4f8cff"));
    private static readonly IBrush AudioTint = new ImmutableSolidColorBrush(Color.Parse("#d16bbd"));
    private static readonly IBrush ImageTint = new ImmutableSolidColorBrush(Color.Parse("#2bb3a6"));
    private static readonly IBrush FileTint = new ImmutableSolidColorBrush(Color.Parse("#c9962f"));

    public JobRowViewModel(DownloadJobInfo job, long order)
    {
        Id = job.Id;
        Order = order;
        Update(job);
    }

    public string Id { get; }

    /// <summary>When the row was first seen (newer rows sort first when there is no last-try time).</summary>
    public long Order { get; }

    public DownloadJobInfo Job { get; private set; } = new();

    [ObservableProperty] public partial string Name { get; set; } = "";
    [ObservableProperty] public partial string Kind { get; set; } = "";
    [ObservableProperty] public partial Geometry Icon { get; set; } = Icons.File;
    [ObservableProperty] public partial IBrush Tint { get; set; } = FileTint;

    [ObservableProperty] public partial string State { get; set; } = "";
    [ObservableProperty] public partial bool IsRunning { get; set; }
    [ObservableProperty] public partial bool IsCompleted { get; set; }
    /// <summary>A finished video or sound file, which the converter can turn into MP3, M4A or MP4.</summary>
    [ObservableProperty] public partial bool CanConvert { get; set; }

    // ---------- virus check (see Services/VirusCheck.cs): only for downloads finished this session ----------

    /// <summary>"Checking for viruses…", "Checked for viruses: nothing found.", or what was found.</summary>
    [ObservableProperty, NotifyPropertyChangedFor(nameof(HasVirusText))] public partial string VirusText { get; set; } = "";
    [ObservableProperty, NotifyPropertyChangedFor(nameof(BlocksOpening))] public partial bool IsVirusChecking { get; set; }
    /// <summary>The check found a threat, or the file was removed: it must not be opened.</summary>
    [ObservableProperty, NotifyPropertyChangedFor(nameof(BlocksOpening))] public partial bool IsThreat { get; set; }
    public bool HasVirusText => VirusText.Length > 0;
    /// <summary>"Open" waits: a threat was found, or a program or archive is still being checked.</summary>
    public bool BlocksOpening => IsThreat || (IsVirusChecking && Output is { } o && Services.VirusCheck.IsRisky(o));
    public string? Page => Job.Page;
    [ObservableProperty] public partial bool IsFailed { get; set; }
    [ObservableProperty] public partial bool IsCancelled { get; set; }
    [ObservableProperty] public partial bool IsFinished { get; set; }
    [ObservableProperty] public partial bool IsPaused { get; set; }
    /// <summary>Waiting for a free slot (see the "at once" setting).</summary>
    [ObservableProperty] public partial bool IsQueued { get; set; }
    /// <summary>Running (pause keeps what it has) or queued (pause takes it out of the queue).</summary>
    [ObservableProperty] public partial bool CanPause { get; set; }
    /// <summary>The server can continue it (paused, or failed with its partial data kept).</summary>
    [ObservableProperty] public partial bool CanResume { get; set; }
    /// <summary>Anything but a running download can be removed from the list.</summary>
    [ObservableProperty] public partial bool CanRemove { get; set; }
    /// <summary>Running (stop it), or queued or paused (discard what it has).</summary>
    [ObservableProperty] public partial bool CanCancel { get; set; }
    [ObservableProperty] public partial string StateLabel { get; set; } = "";

    /// <summary>Waiting to start (queued, or later for the schedule): it has a place in the queue.</summary>
    public bool IsWaiting => Job.QueuedAt != null;
    public DateTimeOffset QueuedAt => Job.QueuedAt ?? DateTimeOffset.MaxValue;
    /// <summary>1 = starts next; 0 = not waiting.</summary>
    [ObservableProperty] public partial int QueuePos { get; set; }
    [ObservableProperty] public partial string QueueText { get; set; } = "";
    [ObservableProperty] public partial bool CanMoveUp { get; set; }
    [ObservableProperty] public partial bool CanMoveDown { get; set; }
    private string _baseLabel = "";

    /// <summary>Its place among the waiting downloads (0 when it is not waiting), shown as "Queued · 2".</summary>
    public void SetQueuePlace(int pos, int count)
    {
        QueuePos = pos;
        QueueText = pos > 0 ? $"{pos} of {count} waiting to start" : "";
        CanMoveUp = pos > 1;
        CanMoveDown = pos > 0 && pos < count;
        StateLabel = pos > 0 && count > 1 ? $"{_baseLabel} · {pos}" : _baseLabel;
        OnPropertyChanged(nameof(IsWaiting));
    }

    /// <summary>The queue it belongs to ("main" for the built-in one).</summary>
    public string QueueId => string.IsNullOrEmpty(Job.Queue) ? QueueInfo.MainId : Job.Queue;

    private bool _queueStopped;

    /// <summary>Its queue is stopped: a waiting row says it waits for the queue to start, not for a slot.</summary>
    public void SetQueueStopped(bool stopped)
    {
        if (_queueStopped == stopped) return;
        _queueStopped = stopped;
        if (IsQueued) SubText = QueuedText(Job);
    }

    private string QueuedText(DownloadJobInfo j)
    {
        var why = _queueStopped ? "Waiting for its queue to start" : "Waiting for a free slot";
        return j.OverallDone > 0 ? $"{why} · {BytesText}" : why;
    }

    [ObservableProperty] public partial double Percent { get; set; }
    [ObservableProperty] public partial bool IsIndeterminate { get; set; }
    [ObservableProperty] public partial string PercentText { get; set; } = "";
    [ObservableProperty] public partial string BytesText { get; set; } = "";
    [ObservableProperty] public partial string SpeedText { get; set; } = "—";
    [ObservableProperty] public partial string EtaText { get; set; } = "—";
    [ObservableProperty] public partial string SubText { get; set; } = "";
    [ObservableProperty] public partial string LastTryText { get; set; } = "";
    [ObservableProperty] public partial bool HasLastTry { get; set; }

    [ObservableProperty] public partial string NoteText { get; set; } = "";
    [ObservableProperty] public partial bool HasNote { get; set; }
    [ObservableProperty] public partial string ErrorText { get; set; } = "";
    [ObservableProperty] public partial bool HasError { get; set; }
    [ObservableProperty] public partial IReadOnlyList<JobStep> Steps { get; set; } = Array.Empty<JobStep>();

    /// <summary>Bytes per second, 0 unless running.</summary>
    public double SpeedBytes => IsRunning ? Job.Speed : 0;

    public DateTimeOffset LastTry => Job.LastTry;
    public string? Output => Job.Output;
    public string OutDir => Job.OutDir;

    /// <summary>Copies a new snapshot in. Returns true when the state changed (the row may move to another filter).</summary>
    public bool Update(DownloadJobInfo j)
    {
        bool stateChanged = j.State != State;
        bool placeChanged = j.QueuedAt != Job.QueuedAt || j.Later != Job.Later || j.Queue != Job.Queue;
        bool stepsChanged = stateChanged || j.Part != Job.Part || j.Parts != Job.Parts || j.Role != Job.Role;
        Job = j;

        Name = string.IsNullOrEmpty(j.FileName) ? "Untitled download" : j.FileName;
        if (Kind != j.Kind)
        {
            Kind = j.Kind;
            Icon = Icons.ForKind(j.Kind);
            Tint = j.Kind switch { "video" => VideoTint, "audio" => AudioTint, "image" => ImageTint, _ => FileTint };
        }

        State = j.State;
        IsRunning = j.State == "running";
        IsCompleted = j.State == "completed";
        CanConvert = IsCompleted && (j.Kind is "video" or "audio") && !string.IsNullOrEmpty(j.Output);
        IsFailed = j.State == "failed";
        IsCancelled = j.State == "cancelled";
        IsFinished = j.IsFinished;
        IsPaused = j.State == "paused";
        IsQueued = j.State == "queued";
        CanPause = IsRunning || IsQueued;
        CanResume = j.CanResume;
        CanRemove = !IsRunning && j.State.Length > 0;
        CanCancel = IsRunning || IsPaused || IsQueued;
        _baseLabel = j.State switch
        {
            "running" => "Downloading",
            "completed" => "Done",
            "failed" => "Failed",
            "cancelled" => "Cancelled",
            "queued" => "Queued",
            "paused" => j.Later ? "Later" : "Paused",
            _ => j.State,
        };
        StateLabel = QueuePos > 0 ? $"{_baseLabel} · {QueuePos}" : _baseLabel;

        IsIndeterminate = IsRunning && j.Indeterminate;
        Percent = IsCompleted ? 100 : j.Percent;
        PercentText = IsCompleted ? "100%" : IsIndeterminate ? "—" : j.Percent.ToString("0.0", Inv) + "%";
        BytesText = IsCompleted
            ? DownloadJobInfo.FormatSize(j.Size > 0 ? j.Size : j.OverallDone)
            : j.OverallTotal > 0 ? j.SizeText : DownloadJobInfo.FormatSize(j.OverallDone) + ", size unknown";
        SpeedText = IsRunning ? j.SpeedText : "—";
        EtaText = IsRunning ? j.EtaText : "—";
        LastTryText = j.HasLastTry ? j.LastTry.ToLocalTime().ToString("MMM d, HH:mm", Inv) : "";
        HasLastTry = LastTryText.Length > 0;

        ErrorText = j.Error?.Message is { Length: > 0 } m ? m : IsFailed ? (j.Message ?? "The download failed.") : "";
        HasError = ErrorText.Length > 0;
        NoteText = j.Notes is { Count: > 0 } ? string.Join(Environment.NewLine, j.Notes) : "";
        HasNote = NoteText.Length > 0;

        SubText = j.State switch
        {
            "running" when !string.IsNullOrEmpty(j.Notice) => j.Notice!,
            "running" => j.Parts > 1 ? $"{BytesText} · step {Math.Max(j.Part, 1)} of {j.Parts}" : BytesText,
            "completed" => LastTryText.Length > 0 ? $"{BytesText} · {LastTryText}" : BytesText,
            "failed" => ErrorText,
            "cancelled" => "Cancelled",
            "paused" => string.IsNullOrEmpty(j.Message) ? $"Paused · {BytesText}" : $"{j.Message} · {BytesText}",
            "queued" => QueuedText(j),
            _ => j.Message ?? "",
        };

        if (stepsChanged) Steps = BuildSteps(j);
        OnPropertyChanged(nameof(SpeedBytes));
        return stateChanged || placeChanged;   // the queue places are worked out again
    }

    /// <summary>What a screen reader announces for the row ("video.mp4, Downloading, 43.2%").</summary>
    public override string ToString() => $"{Name}, {StateLabel}, {PercentText}";

    private static IReadOnlyList<JobStep> BuildSteps(DownloadJobInfo j)
    {
        string Cap(string? s) => string.IsNullOrEmpty(s) ? "" : char.ToUpperInvariant(s[0]) + s[1..];
        string Final() => j.State switch
        {
            "completed" => "done",
            "failed" => "failed",
            "cancelled" => "cancelled",
            "paused" => "paused",
            "queued" => "waiting",
            _ => "downloading",
        };

        if (j.Parts <= 1)
        {
            var label = j.Kind switch { "video" => "Video", "audio" => "Audio", "image" => "Image", _ => "File" };
            return new[] { new JobStep(label, Final()) };
        }

        int current = Math.Clamp(j.Part, 1, j.Parts);
        var steps = new List<JobStep>(j.Parts);
        for (int k = 1; k <= j.Parts; k++)
        {
            string label = k == current && !string.IsNullOrEmpty(j.Role) ? Cap(j.Role) : $"Part {k}";
            string state = j.State == "completed" ? "done"
                : k < current ? "done"
                : k == current ? Final()
                : "waiting";
            steps.Add(new JobStep(label, state));
        }
        return steps;
    }
}
