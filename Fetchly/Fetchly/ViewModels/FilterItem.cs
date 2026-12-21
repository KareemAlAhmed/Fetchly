using Avalonia.Media;
using CommunityToolkit.Mvvm.ComponentModel;
using System;

namespace Fetchly.ViewModels;

/// <summary>One sidebar entry: a status ("Downloading") or a type ("Video") with its row count.</summary>
public partial class FilterItem : ObservableObject
{
    public FilterItem(string key, string label, Func<JobRowViewModel, bool> match, IBrush? dot = null, Geometry? icon = null)
    {
        Key = key;
        Label = label;
        Match = match;
        Dot = dot;
        Icon = icon;
    }

    public string Key { get; }
    public string Label { get; }
    public Func<JobRowViewModel, bool> Match { get; }
    public IBrush? Dot { get; }
    public Geometry? Icon { get; }

    [ObservableProperty] public partial int Count { get; set; }

    /// <summary>What a screen reader announces for the list item ("Downloading, 3").</summary>
    public override string ToString() => $"{Label}, {Count}";
}
