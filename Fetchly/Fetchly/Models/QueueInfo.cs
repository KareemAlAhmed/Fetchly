using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json.Serialization;

namespace Fetchly.Models
{
    /// <summary>One download queue as the engine reports it (GET /v1/queues, the "queues" event).
    /// The built-in "main" queue always runs with the overall limit; the user's own queues have
    /// their own limit and a Start/Stop switch.</summary>
    public sealed class QueueInfo
    {
        public const string MainId = "main";

        [JsonPropertyName("id")] public string Id { get; set; } = "";
        [JsonPropertyName("name")] public string Name { get; set; } = "";
        /// <summary>How many of its downloads run at once.</summary>
        [JsonPropertyName("max")] public int Max { get; set; }
        [JsonPropertyName("running")] public bool Running { get; set; }
        [JsonPropertyName("builtin")] public bool BuiltIn { get; set; }
        [JsonPropertyName("active")] public int Active { get; set; }
        [JsonPropertyName("waiting")] public int Waiting { get; set; }
    }

    /// <summary>A queue in an "Add to" picker.</summary>
    public sealed record QueueChoice(string Id, string Name, bool Running, bool BuiltIn)
    {
        public override string ToString() => Name;
    }

    /// <summary>What the "Add to" pickers offer. The main window sets the sources once the engine is up.</summary>
    public static class QueueChoices
    {
        /// <summary>The engine's queues, the main one first.</summary>
        public static Func<IReadOnlyList<QueueInfo>>? Source { get; set; }

        /// <summary>The queue picked by default: the one selected in the main window's sidebar, else the main one.</summary>
        public static Func<string?>? Preferred { get; set; }

        public static IReadOnlyList<QueueChoice> List()
        {
            var list = (Source?.Invoke() ?? Array.Empty<QueueInfo>())
                .Select(q => new QueueChoice(q.Id, q.Name, q.Running, q.BuiltIn)).ToList();
            if (!list.Any(q => q.Id == QueueInfo.MainId)) list.Insert(0, new QueueChoice(QueueInfo.MainId, "Main", true, true));
            return list;
        }

        public static QueueChoice PreferredIn(IReadOnlyList<QueueChoice> list)
            => list.FirstOrDefault(q => q.Id == Preferred?.Invoke()) ?? list[0];
    }
}
