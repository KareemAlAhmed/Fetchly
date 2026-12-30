using Avalonia.Media;
using Avalonia.Media.Immutable;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Dialogs.QueueDialog;
using Fetchly.Models;
using Fetchly.Service;
using Fetchly.Services;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Linq;
using System.Threading.Tasks;

namespace Fetchly.ViewModels;

/// <summary>One queue in the sidebar: its name, whether it runs, and how many unfinished downloads it holds.</summary>
public partial class QueueItem : ObservableObject
{
    private static readonly IBrush RunningDot = new ImmutableSolidColorBrush(Color.Parse("#22c55e"));
    private static readonly IBrush StoppedDot = new ImmutableSolidColorBrush(Color.Parse("#8b93a1"));

    public QueueItem(QueueInfo q)
    {
        Id = q.Id;
        Update(q);
    }

    public string Id { get; }

    [ObservableProperty] public partial string Name { get; set; } = "";
    [ObservableProperty] public partial int Max { get; set; }
    [ObservableProperty, NotifyPropertyChangedFor(nameof(Dot), nameof(StateText))] public partial bool Running { get; set; }
    [ObservableProperty, NotifyPropertyChangedFor(nameof(StateText))] public partial bool BuiltIn { get; set; }
    /// <summary>Its downloads not finished yet (running, waiting, paused, failed).</summary>
    [ObservableProperty] public partial int Count { get; set; }

    public IBrush Dot => Running ? RunningDot : StoppedDot;
    public string StateText => BuiltIn ? "Always runs" : Running ? "Running" : "Stopped";

    public void Update(QueueInfo q)
    {
        Name = q.Name;
        Max = q.Max;
        Running = q.Running;
        BuiltIn = q.BuiltIn;
    }

    /// <summary>What the pickers and a screen reader show.</summary>
    public override string ToString() => Name;
}

public partial class MainViewModel
{
    /// <summary>The queues, the main one first, as the engine lists them.</summary>
    public ObservableCollection<QueueItem> Queues { get; } = new();

    /// <summary>The queue picked in the sidebar: the list shows only its downloads (null = every queue).</summary>
    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(ListTitle), nameof(HasQueueSelected), nameof(HasCustomQueue), nameof(IsMainQueueOrNone),
        nameof(CanStartQueue), nameof(CanStopQueue), nameof(QueueStateText), nameof(EditQueueText), nameof(EditQueueTip))]
    public partial QueueItem? SelectedQueue { get; set; }

    public bool HasQueueSelected => SelectedQueue != null;
    /// <summary>One of the user's queues is picked: its own Start/Stop and "at a time" show.</summary>
    public bool HasCustomQueue => SelectedQueue is { BuiltIn: false };
    /// <summary>The overall "at a time" picker shows: it is the main queue's limit.</summary>
    public bool IsMainQueueOrNone => !HasCustomQueue;
    public bool CanStartQueue => SelectedQueue is { BuiltIn: false, Running: false };
    public bool CanStopQueue => SelectedQueue is { BuiltIn: false, Running: true };
    public string QueueStateText => SelectedQueue == null ? "" : SelectedQueue.BuiltIn ? "Always runs" : SelectedQueue.Running ? "Running" : "Stopped";

    // The main queue's number at a time is the header's picker, so there is only its name to edit.
    public string EditQueueText => HasCustomQueue ? "Edit…" : "Rename…";
    public string EditQueueTip => HasCustomQueue ? "Change this queue's name and how many it downloads at a time" : "Rename this queue";

    /// <summary>The picked queue's own limit (one of the user's queues).</summary>
    [ObservableProperty] public partial AtOnceOption? QueueAtOnce { get; set; }

    private bool _quietQueue;   // the code, not the user, is setting a queue picker

    partial void OnSelectedQueueChanged(QueueItem? value)
    {
        SyncQueueAtOnce();
        Refresh();
    }

    private void SyncQueueAtOnce()
    {
        _quietQueue = true;
        QueueAtOnce = SelectedQueue is { BuiltIn: false } q
            ? AtOnceOptions.FirstOrDefault(o => o.Value == q.Max) ?? new AtOnceOption(q.Max)
            : null;
        _quietQueue = false;
    }

    partial void OnQueueAtOnceChanged(AtOnceOption? oldValue, AtOnceOption? newValue)
    {
        if (_quietQueue || newValue == null || SelectedQueue is not { BuiltIn: false } q || newValue.Value == q.Max) return;
        _ = QueueCall(() => _api!.SetQueueMaxAsync(q.Id, newValue.Value), "change how many it runs at once");
    }

    /// <summary>The engine's queue list changed: update the sidebar in place (the selection stays).</summary>
    private void OnQueuesChanged(IReadOnlyList<QueueInfo> list)
    {
        var byId = Queues.ToDictionary(q => q.Id);
        var keep = list.Select(q => q.Id).ToHashSet();
        for (int i = Queues.Count - 1; i >= 0; i--)
            if (!keep.Contains(Queues[i].Id)) Queues.RemoveAt(i);   // a removed selected queue clears the selection
        for (int i = 0; i < list.Count; i++)
        {
            if (byId.TryGetValue(list[i].Id, out var item)) item.Update(list[i]);
            else item = new QueueItem(list[i]);
            int at = Queues.IndexOf(item);
            if (at < 0) Queues.Insert(i, item);
            else if (at != i) Queues.Move(at, i);
        }
        OnPropertyChanged(nameof(CanStartQueue));
        OnPropertyChanged(nameof(CanStopQueue));
        OnPropertyChanged(nameof(QueueStateText));
        OnPropertyChanged(nameof(ListTitle));
        OnPropertyChanged(nameof(HasUserQueues));
        SyncQueueAtOnce();
        Refresh();
    }

    /// <summary>The user made at least one queue: the row's queue picker shows.</summary>
    public bool HasUserQueues => Queues.Count > 1;

    private string QueueName(string id) => Queues.FirstOrDefault(q => q.Id == id)?.Name ?? "Main";

    /// <summary>Per queue: its unfinished downloads, the waiting ones' places, and whether a waiting
    /// row's queue is stopped. Called from <see cref="Refresh"/>.</summary>
    private void RefreshQueuePlaces()
    {
        var running = Queues.Where(q => q.Running).Select(q => q.Id).ToHashSet();
        running.Add(QueueInfo.MainId);
        foreach (var r in _byId.Values) if (!r.IsWaiting && r.QueuePos != 0) r.SetQueuePlace(0, 0);
        foreach (var line in _byId.Values.Where(r => r.IsWaiting).GroupBy(r => r.QueueId))
        {
            var waiting = line.OrderBy(r => r.QueuedAt).ToList();
            for (int i = 0; i < waiting.Count; i++) waiting[i].SetQueuePlace(i + 1, waiting.Count);
        }
        foreach (var r in _byId.Values) r.SetQueueStopped(!running.Contains(r.QueueId) && Queues.Any(q => q.Id == r.QueueId));
        foreach (var q in Queues) q.Count = _byId.Values.Count(r => r.QueueId == q.Id && !r.IsFinished);
        SyncRowQueue();
    }

    // ---------- the selected download's queue ----------

    /// <summary>The queue of the selected download; picking another moves it there.</summary>
    [ObservableProperty] public partial QueueItem? RowQueue { get; set; }

    /// <summary>The selected download can change queue (not finished, and there is more than one queue).</summary>
    public bool CanChangeRowQueue => HasUserQueues && SelectedRow is { IsFinished: false };

    partial void OnSelectedRowChanged(JobRowViewModel? value) => SyncRowQueue();

    private void SyncRowQueue()
    {
        _quietQueue = true;
        RowQueue = SelectedRow == null ? null : Queues.FirstOrDefault(q => q.Id == SelectedRow.QueueId);
        _quietQueue = false;
        OnPropertyChanged(nameof(CanChangeRowQueue));
    }

    partial void OnRowQueueChanged(QueueItem? oldValue, QueueItem? newValue)
    {
        if (_quietQueue || newValue == null || SelectedRow is not { } row || row.QueueId == newValue.Id) return;
        using (ApiService.Because($"Details: moved to queue {newValue.Id}"))
            _ = QueueCall(() => _api!.MoveToQueueAsync(row.Id, newValue.Id), "move it to that queue");
    }

    // ---------- commands ----------

    [RelayCommand]
    private Task NewQueue() => MakeQueueAsync();

    /// <summary>Asks for a new queue and shows it; its id, or null when the user changed their mind.</summary>
    private async Task<string?> MakeQueueAsync()
    {
        if (_api == null || MainWindow() is not { } owner) return null;
        var api = _api;
        string? made = null;
        var vm = new QueueViewModel("New queue", "", 1, askMax: true, "Create", async (name, max) =>
        {
            using (ApiService.Because("New queue: Create"))
                made = (await api.CreateQueueAsync(name, max)).Id;
        });
        await QueueView.ShowAsync(owner, vm);
        if (made == null) return null;
        if (Queues.FirstOrDefault(q => q.Id == made) is { } item) SelectedQueue = item;
        else _pendingSelect = made;   // the "queues" event may come later
        return made;
    }

    private string? _pendingSelect;   // a queue just made, to select once the engine lists it

    // The queue commands are for the queue given (the sidebar's right-click menu), else the one picked.

    [RelayCommand]
    private async Task EditQueue(QueueItem? q)
    {
        q ??= SelectedQueue;
        if (_api == null || q == null || MainWindow() is not { } owner) return;
        var api = _api;
        var vm = new QueueViewModel(q.BuiltIn ? "Rename queue" : "Edit queue", q.Name, q.Max, askMax: !q.BuiltIn, "Save", async (name, max) =>
        {
            using (ApiService.Because("Edit queue: Save"))
            {
                if (name != q.Name) await api.RenameQueueAsync(q.Id, name);
                if (!q.BuiltIn && max != q.Max) await api.SetQueueMaxAsync(q.Id, max);
            }
        });
        await QueueView.ShowAsync(owner, vm);
    }

    [RelayCommand]
    private Task StartQueue(QueueItem? q)
    {
        q ??= SelectedQueue;
        if (q is not { BuiltIn: false }) return Task.CompletedTask;
        using (ApiService.Because("Queue: Start"))
            return QueueCall(() => _api!.RunQueueAsync(q.Id, true), "start the queue");
    }

    [RelayCommand]
    private Task StopQueue(QueueItem? q)
    {
        q ??= SelectedQueue;
        if (q is not { BuiltIn: false }) return Task.CompletedTask;
        using (ApiService.Because("Queue: Stop"))
            return QueueCall(() => _api!.RunQueueAsync(q.Id, false), "stop the queue");
    }

    /// <summary>Deletes the picked queue; its downloads move to the main queue (nothing is lost).</summary>
    [RelayCommand]
    private Task DeleteQueue(QueueItem? q)
    {
        q ??= SelectedQueue;
        if (q is not { BuiltIn: false }) return Task.CompletedTask;
        using (ApiService.Because("Queue: Delete"))
            return QueueCall(() => _api!.DeleteQueueAsync(q.Id), "delete the queue");
    }

    private async Task QueueCall(Func<Task> call, string what)
    {
        if (_api == null) return;
        try { await call(); }
        catch (Exception ex) { ShowNotice($"Could not {what}: " + ApiService.Describe(ex)); }
    }

    private void AttachQueues(DownloadManager downloads)
    {
        downloads.QueuesChanged += list =>
        {
            OnQueuesChanged(list);
            if (_pendingSelect != null && Queues.FirstOrDefault(q => q.Id == _pendingSelect) is { } made)
            {
                _pendingSelect = null;
                SelectedQueue = made;
            }
        };
        OnQueuesChanged(downloads.Queues);
        QueueChoices.Source = () => downloads.Queues;
    }
}
