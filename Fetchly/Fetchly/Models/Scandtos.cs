using System;
using System.Collections.Generic;
using System.Text;
using System.Text.Json.Serialization;

namespace Fetchly.Models
{
    public sealed class ScanResponse
    {
        [JsonPropertyName("scan_id")] public string ScanId { get; set; } = "";
        [JsonPropertyName("url")] public string Url { get; set; } = "";
        [JsonPropertyName("expires_in_seconds")] public int ExpiresInSeconds { get; set; }
        [JsonPropertyName("default_quality")] public List<ScanItem>? DefaultQuality { get; set; }
        [JsonPropertyName("items")] public List<ScanItem>? Items { get; set; }
        [JsonPropertyName("count")] public int Count { get; set; }
        [JsonPropertyName("hidden_images")] public int HiddenImages { get; set; }
        [JsonPropertyName("warnings")] public List<string>? Warnings { get; set; }
    }

    public sealed class ScanItem
    {
        [JsonPropertyName("kind")] public string Kind { get; set; } = "";
        [JsonPropertyName("title")] public string? Title { get; set; }
        [JsonPropertyName("source")] public string? Source { get; set; }
        [JsonPropertyName("variants")] public List<ScanVariant>? Variants { get; set; }
        [JsonPropertyName("subtitles")] public List<ScanSubtitle>? Subtitles { get; set; }
    }

    /// <summary>A language the video has subtitles in. Lang is the engine's key ("en", "en-orig").</summary>
    public sealed class ScanSubtitle
    {
        [JsonPropertyName("lang")] public string Lang { get; set; } = "";
        [JsonPropertyName("name")] public string? Name { get; set; }
        [JsonPropertyName("auto")] public bool Auto { get; set; }
    }

    public sealed class ScanVariant
    {
        [JsonPropertyName("n")] public int N { get; set; }
        [JsonPropertyName("label")] public string Label { get; set; } = "";
        [JsonPropertyName("protocol")] public string? Protocol { get; set; }
        [JsonPropertyName("format")] public string? Format { get; set; }
        [JsonPropertyName("width")] public int Width { get; set; }
        [JsonPropertyName("height")] public int Height { get; set; }
        [JsonPropertyName("codec")] public string? Codec { get; set; }
        [JsonPropertyName("bitrate")] public int Bitrate { get; set; }
        [JsonPropertyName("size")] public long Size { get; set; }
        [JsonPropertyName("has_audio")] public bool HasAudio { get; set; }
        [JsonPropertyName("video_only")] public bool VideoOnly { get; set; }
        [JsonPropertyName("alts")] public List<string>? Alts { get; set; }
    }
}

namespace Fetchly.Models
{
    /// <summary>POST /v1/plan: what a download would be, before it starts.</summary>
    public sealed class PlanResponse
    {
        [JsonPropertyName("name")] public string Name { get; set; } = "";
        [JsonPropertyName("ext")] public string Ext { get; set; } = "";
        [JsonPropertyName("kind")] public string Kind { get; set; } = "";
        [JsonPropertyName("size")] public long Size { get; set; }
        [JsonPropertyName("size_known")] public bool SizeKnown { get; set; }
        [JsonPropertyName("parts")] public int Parts { get; set; }
        [JsonPropertyName("page_url")] public string PageUrl { get; set; } = "";
    }
}
