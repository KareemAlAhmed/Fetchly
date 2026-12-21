using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace Fetchly.Settings
{
    /// <summary>A kind of download with its own folder, as in XDM: Video, Music, Documents...</summary>
    public sealed class Category
    {
        [JsonPropertyName("id")] public string Id { get; set; } = "";
        [JsonPropertyName("name")] public string Name { get; set; } = "";
        /// <summary>The dot's colour, "#rrggbb".</summary>
        [JsonPropertyName("color")] public string Color { get; set; } = "#8b93a1";
        /// <summary>Where its downloads go; empty = a folder named after it in the download folder.</summary>
        [JsonPropertyName("folder")] public string Folder { get; set; } = "";
        /// <summary>File extensions (no dot) that belong here.</summary>
        [JsonPropertyName("ext")] public List<string> Extensions { get; set; } = new();
        [JsonIgnore] public bool BuiltIn { get; set; }

        /// <summary>The folder its downloads are saved in.</summary>
        [JsonIgnore]
        public string FolderPath => !string.IsNullOrWhiteSpace(Folder) && Path.IsPathFullyQualified(Folder)
            ? Folder
            : Path.Combine(AppSettings.LoadDownloadFolder(), Name);
    }

    /// <summary>The categories: six built in (their folders can be changed) and the user's own.</summary>
    public static class Categories
    {
        private const string Key = "Categories";

        public const string Video = "video", Music = "music", Documents = "documents",
            Compressed = "compressed", Programs = "programs", Other = "other";

        private static List<Category> BuiltIns() => new()
        {
            New(Video, "Video", "#4f8cff", "mp4 mkv webm mov avi flv wmv m4v 3gp ts mpg mpeg"),
            New(Music, "Music", "#d16bbd", "mp3 m4a aac ogg oga opus wav flac wma"),
            New(Documents, "Documents", "#c9962f", "pdf doc docx xls xlsx ppt pptx txt rtf odt ods csv epub"),
            New(Compressed, "Compressed", "#8b5cf6", "zip rar 7z tar gz tgz bz2 xz iso img"),
            New(Programs, "Programs", "#22c55e", "exe msi msix apk dmg pkg deb rpm appimage"),
            New(Other, "Other", "#8b93a1", ""),
        };

        private static Category New(string id, string name, string color, string ext) => new()
        {
            Id = id, Name = name, Color = color, BuiltIn = true,
            Extensions = ext.Split(' ', StringSplitOptions.RemoveEmptyEntries).ToList(),
        };

        // Colours for the user's own categories, in turn.
        private static readonly string[] Palette = { "#ef4444", "#f97316", "#14b8a6", "#0ea5e9", "#a855f7", "#ec4899", "#84cc16" };

        /// <summary>All categories: the built-in ones (with any folder the user set), then the user's own.</summary>
        public static List<Category> Load()
        {
            var list = BuiltIns();
            foreach (var s in Stored())
            {
                var b = list.FirstOrDefault(c => c.BuiltIn && c.Id == s.Id);
                if (b != null) b.Folder = s.Folder;
                else if (!string.IsNullOrWhiteSpace(s.Name) && !string.IsNullOrWhiteSpace(s.Id)) list.Add(s);
            }
            return list;
        }

        private static List<Category> Stored()
        {
            try
            {
                if (AppSettings.LoadValue(Key) is { } json)
                    return JsonSerializer.Deserialize<List<Category>>(json) ?? new();
            }
            catch (JsonException) { }
            return new();
        }

        /// <summary>Keeps the built-in categories' folders and the user's own categories.</summary>
        public static void Save(IEnumerable<Category> all)
        {
            var keep = all.Where(c => !c.BuiltIn || !string.IsNullOrWhiteSpace(c.Folder))
                          .Select(c => c.BuiltIn ? new Category { Id = c.Id, Folder = c.Folder } : c)
                          .ToList();
            AppSettings.SaveValue(Key, JsonSerializer.Serialize(keep));
        }

        /// <summary>Adds a category of the user's (its folder: one named after it in the download folder).</summary>
        public static Category Add(string name)
        {
            var all = Load();
            var own = all.Count(c => !c.BuiltIn);
            var c = new Category { Id = "c" + Guid.NewGuid().ToString("N")[..8], Name = name.Trim(), Color = Palette[own % Palette.Length] };
            all.Add(c);
            Save(all);
            return c;
        }

        /// <summary>The category a file belongs in: by its extension first, then by the engine's kind
        /// (video, audio, document, archive, program); Other when nothing fits.</summary>
        public static Category ForFile(IReadOnlyList<Category> all, string? kind, string? ext)
        {
            ext = (ext ?? "").TrimStart('.').ToLowerInvariant();
            if (ext.Length > 0)
            {
                // The user's own categories first: they were made to catch something.
                var byExt = all.Where(c => !c.BuiltIn).Concat(all.Where(c => c.BuiltIn))
                               .FirstOrDefault(c => c.Extensions.Contains(ext, StringComparer.OrdinalIgnoreCase));
                if (byExt != null) return byExt;
            }
            var id = kind switch
            {
                "video" => Video,
                "audio" => Music,
                "document" => Documents,
                "archive" => Compressed,
                "program" => Programs,
                _ => Other,
            };
            return all.First(c => c.Id == id);
        }
    }
}
