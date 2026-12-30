using Avalonia.Media;
using Fetchly.Controls;
using Fetchly.Models;
using Fetchly.Service;
using System;
using System.Collections.Generic;
using System.Linq;
using System.Threading.Tasks;

namespace Fetchly.ViewModels;

/// <summary>One line of a right-click menu. <see cref="Separator"/> draws a line between groups.</summary>
public sealed record MenuCommand(string Text, Geometry? Icon = null, Func<Task>? Run = null,
    IReadOnlyList<MenuCommand>? Children = null, bool Enabled = true, bool Checked = false)
{
    public static readonly MenuCommand Separator = new("-");
}

/// <summary>The downloads selected in the list (one or several) and the right-click menus. A menu lists
/// only what every selected download can do, and does it to all of them.</summary>
public partial class MainViewModel
{
    /// <summary>The selected downloads, in list order.</summary>
    public IReadOnlyList<JobRowViewModel> SelectedRows { get; private set; } = Array.Empty<JobRowViewModel>();

    /// <summary>Said in the details pane when it has no single download to show.</summary>
    public string NoDetailsText => SelectedRows.Count > 1
        ? $"{SelectedRows.Count} downloads selected.\nRight-click them to see what you can do with all of them."
        : "Select a download to see its details.";

    private bool _refreshing;   // rows are being moved: what the list reports as selected meanwhile is not the user's choice

    /// <summary>The list must select these rows (set by the window, which owns the list).</summary>
    public event Action<IReadOnlyList<JobRowViewModel>>? SelectRequested;

    /// <summary>The list's selection changed.</summary>
    public void OnListSelection(IEnumerable<JobRowViewModel> rows)
    {
        if (!_refreshing) TakeSelection(rows);
    }

    private void TakeSelection(IEnumerable<JobRowViewModel> rows)
    {
        var picked = rows.ToHashSet();
        SelectedRows = Rows.Where(picked.Contains).ToList();
        SelectedRow = SelectedRows.Count == 1 ? SelectedRows[0] : null;
        OnPropertyChanged(nameof(SelectedRows));
        OnPropertyChanged(nameof(NoDetailsText));
    }

    private void Select(IReadOnlyList<JobRowViewModel> rows)
    {
        TakeSelection(rows);
        SelectRequested?.Invoke(rows);
    }

    // ---------- the downloads' menu ----------

    /// <summary>It can wait in a queue: not done or cancelled, and a failed one only if it can go on.</summary>
    private static bool CanQueue(JobRowViewModel r) => r.CanPause || r.IsPaused || (r.IsFailed && r.CanResume);

    /// <summary>The menu for these downloads: what all of them can do.</summary>
    public IReadOnlyList<MenuCommand> MenuFor(IReadOnlyList<JobRowViewModel> rows)
    {
        var groups = new List<List<MenuCommand>>();
        if (rows.Count == 0) return Array.Empty<MenuCommand>();
        var one = rows.Count == 1 ? rows[0] : null;
        bool All(Func<JobRowViewModel, bool> can) => rows.All(can);

        var open = new List<MenuCommand>();
        if (one is { IsCompleted: true }) open.Add(new("Open file", Icons.Open, Do(() => OpenRowFile(one))));
        if (one is { IsFinished: false } or { IsFailed: true }) open.Add(new("Show progress", Icons.Download, Do(() => OpenProgressFor(one.Id))));
        if (one != null) open.Add(new("Show in folder", Icons.Folder, Do(() => ShowRowInFolder(one))));
        groups.Add(open);

        var run = new List<MenuCommand>();
        if (All(r => r.CanPause)) run.Add(new("Pause", Icons.Pause, () => PauseRows(rows)));
        if (All(r => r.CanResume)) run.Add(new("Resume", Icons.Play, () => ResumeRows(rows)));
        if (All(r => r.CanCancel)) run.Add(new(one != null ? "Cancel download" : "Cancel downloads", Icons.Stop, () => CancelRows(rows)));
        groups.Add(run);

        var queue = new List<MenuCommand>();
        if (All(CanQueue))
        {
            var to = Queues.Select(q => new MenuCommand(q.BuiltIn || q.Running ? q.Name : q.Name + " (stopped)", null,
                () => MoveRowsToQueue(rows, q.Id), Enabled: !All(r => r.QueueId == q.Id), Checked: All(r => r.QueueId == q.Id))).ToList();
            to.Add(MenuCommand.Separator);
            to.Add(new("New queue…", Icons.Plus, () => MoveRowsToNewQueue(rows)));
            queue.Add(new("Move to queue", Icons.Archive, Children: to));
        }
        if (All(r => r.IsWaiting) && rows.Select(r => r.QueueId).Distinct().Count() == 1)
        {
            // Together they go first or last; one step at a time only for a single one.
            queue.Add(new("Start first", Icons.ToTop, () => MoveRows(rows, "top"), Enabled: rows.Any(r => r.CanMoveUp)));
            if (one != null)
            {
                queue.Add(new("Move up", Icons.ChevronUp, () => MoveRows(rows, "up"), Enabled: one.CanMoveUp));
                queue.Add(new("Move down", Icons.ChevronDown, () => MoveRows(rows, "down"), Enabled: one.CanMoveDown));
            }
            queue.Add(new("Start last", Icons.ToBottom, () => MoveRows(rows, "bottom"), Enabled: rows.Any(r => r.CanMoveDown)));
        }
        groups.Add(queue);

        var file = new List<MenuCommand>();
        if (one is { CanConvert: true }) file.Add(new("Convert…", Icons.Audio, Do(() => ConvertCommand.Execute(null))));
        if (one is { IsCompleted: true }) file.Add(new("Checksum…", Icons.Shield, Do(() => ChecksumCommand.Execute(null))));
        groups.Add(file);

        if (All(r => r.CanRemove)) groups.Add(new() { new("Remove from the list", Icons.Trash, () => RemoveRows(rows)) });

        return Join(groups);
    }

    /// <summary>The menu for a queue in the sidebar.</summary>
    public IReadOnlyList<MenuCommand> MenuFor(QueueItem? q)
    {
        var groups = new List<List<MenuCommand>>();
        if (q is { BuiltIn: false })
            groups.Add(new() { q.Running
                ? new("Stop", Icons.Stop, () => StopQueueCommand.ExecuteAsync(q))
                : new("Start", Icons.Play, () => StartQueueCommand.ExecuteAsync(q)) });
        if (q != null)
            groups.Add(new() { new(q.BuiltIn ? "Rename…" : "Edit…", Icons.Settings, () => EditQueueCommand.ExecuteAsync(q)) });
        if (q is { BuiltIn: false })
            groups[^1].Add(new("Delete (its downloads move to the main queue)", Icons.Trash, () => DeleteQueueCommand.ExecuteAsync(q)));
        groups.Add(new() { new("New queue…", Icons.Plus, () => NewQueueCommand.ExecuteAsync(null)) });
        return Join(groups);
    }

    private static Func<Task> Do(Action a) => () => { a(); return Task.CompletedTask; };

    private static IReadOnlyList<MenuCommand> Join(IEnumerable<List<MenuCommand>> groups)
    {
        var menu = new List<MenuCommand>();
        foreach (var g in groups.Where(g => g.Count > 0))
        {
            if (menu.Count > 0) menu.Add(MenuCommand.Separator);
            menu.AddRange(g);
        }
        return menu;
    }

    // ---------- what the menu does ----------
    // A download may have moved on while the menu was open (finished, say): each action takes
    // only the rows it still fits.

    private async Task OnRows(string because, string what, Func<ApiService, Task> act)
    {
        if (_api == null) return;
        using var b = ApiService.Because(because);
        try { await act(_api); }
        catch (Exception ex) { ShowNotice($"Could not {what}: " + ApiService.Describe(ex)); }
    }

    /// <summary>The waiting ones first, so slots freed by the running ones do not start them.</summary>
    private static async Task WaitingFirst(IEnumerable<JobRowViewModel> rows, Func<string, Task> act)
    {
        var list = rows.ToList();
        await Task.WhenAll(list.Where(r => !r.IsRunning).Select(r => act(r.Id)));
        await Task.WhenAll(list.Where(r => r.IsRunning).Select(r => act(r.Id)));
    }

    private Task PauseRows(IReadOnlyList<JobRowViewModel> rows) => OnRows("Menu: Pause", "pause",
        api => WaitingFirst(rows.Where(r => r.CanPause), id => api.PauseDownloadAsync(id)));

    private Task CancelRows(IReadOnlyList<JobRowViewModel> rows) => OnRows("Menu: Cancel", "cancel",
        api => WaitingFirst(rows.Where(r => r.CanCancel), id => api.CancelDownloadAsync(id)));

    private Task RemoveRows(IReadOnlyList<JobRowViewModel> rows) => OnRows("Menu: Remove", "remove",
        api => Task.WhenAll(rows.Where(r => r.CanRemove).Select(r => api.RemoveDownloadAsync(r.Id)).ToList()));

    private Task ResumeRows(IReadOnlyList<JobRowViewModel> rows) => OnRows("Menu: Resume", "resume", async api =>
    {
        foreach (var r in rows.Where(r => r.CanResume).ToList()) await api.ResumeDownloadAsync(r.Id);   // in list order
    });

    private Task MoveRowsToQueue(IReadOnlyList<JobRowViewModel> rows, string queue) => OnRows("Menu: moved to queue " + queue, "move it to that queue", async api =>
    {
        // One by one, so they join the line in order: those downloading, then the waiting ones as they
        // would have started, then the paused ones as listed.
        var line = rows.Where(r => CanQueue(r) && r.QueueId != queue)
            .OrderBy(r => r.IsRunning ? 0 : r.IsWaiting ? 1 : 2).ThenBy(r => r.QueuePos).ToList();
        foreach (var r in line) await api.MoveToQueueAsync(r.Id, queue);
    });

    private async Task MoveRowsToNewQueue(IReadOnlyList<JobRowViewModel> rows)
    {
        if (await MakeQueueAsync() is not { } id) return;
        // The new queue is now the one shown: without other filters, so its downloads are seen.
        SelectedKind = null;
        SelectedStatus = StatusFilters[0];
        await MoveRowsToQueue(rows, id);
    }

    private Task MoveRows(IReadOnlyList<JobRowViewModel> rows, string to) => OnRows("Menu: move in queue: " + to, "move it", async api =>
    {
        // Several keep their order: to the top the last goes first, to the bottom the first does.
        var line = rows.Where(r => r.IsWaiting).OrderBy(r => to == "top" ? -r.QueuePos : r.QueuePos).ToList();
        foreach (var r in line) await api.MoveDownloadAsync(r.Id, to);
    });
}
