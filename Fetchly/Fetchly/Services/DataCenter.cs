 
using CommunityToolkit.Mvvm.ComponentModel;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Diagnostics;
using System.Linq;
using System.Security.Cryptography.X509Certificates;
using System.Text;
using System.Threading.Tasks;

namespace Fetchly.Service
{
    using CommunityToolkit.Mvvm.ComponentModel;

    namespace Fetchly.ViewModels
    {
        public partial class SelectableItem<T> : ObservableObject
        {
            public T Item { get; }

            [ObservableProperty] private bool _isSelected;

            public SelectableItem(T item, bool isSelected)
            {
                Item = item;
                _isSelected = isSelected;
            }
        }
    }
    //public class LookupStore
    //{
    //    public Dictionary<long, CategoryRecord> Categories { get; } = new();
    //    public Dictionary<long, SubCategoryRecord> SubCategories { get; } = new();
    //    public Dictionary<long, TagRecord> Tags { get; } = new();
    //}
    public partial class DataCenter : ObservableObject
    {
        //public LookupStore Lookup { get; } = new(); 
        //public ObservableCollection<CategoryRecord> AllCategories { get; set; }
        //public ObservableCollection<TagRecord> AllTags { get; set; }
        //public ObservableCollection<SubCategoryRecord> AllSubCategories { get; set; }
        //public BulkObservableCollection<FileRecord> AllData { get; } = new();
        //public BulkObservableCollection<SourceRecord> AllSourceFolder { get; } = new();

        //[ObservableProperty] public PropertyTreeDefinition _propertyTreeDef;
        [ObservableProperty] public ApiService aPIService;
        public DataCenter()
        {

       
        }

        public static async Task<DataCenter> CreateAsync( ApiService APService)
        {
            var instance = new DataCenter(); 
            //var categoriesTask = APService.GetCategoriesAsync();
            //var tagsTask = APService.GetTagsAsync();
            //var subCatTask = APService.GetSubCategoriesAsync();

            //await Task.WhenAll(categoriesTask, tagsTask, subCatTask);

            //var categories = await categoriesTask;
            //var tags = await tagsTask;
            //var subcategories = await subCatTask;

            //// Build a lookup dictionary for O(1) access
            //var categoryMap = categories.ToDictionary(c => c.Id);
            //if (tags == null)
            //    tags = new List<TagRecord>();
            //if (subcategories == null)
            //    subcategories = new List<SubCategoryRecord>();
            //// Join tags with their category instance
            //var resolvedSubCats = subcategories.Select(t => new SubCategoryRecord
            //{
            //    Id = t.Id,
            //    Name = t.Name,
            //    Color = t.Color,
            //    CategoryId = t.CategoryId,
            //    Category = t.CategoryId.HasValue && categoryMap.TryGetValue(t.CategoryId.Value, out var cat)
            //        ? cat
            //        : null
            //}).ToList();
            //var resolvedTags = tags.Select(t => new TagRecord
            //{
            //    Id = t.Id,
            //    Name = t.Name,
            //    Color = t.Color,
            //    CategoryId = t.CategoryId,
            //    Category = t.CategoryId.HasValue && categoryMap.TryGetValue(t.CategoryId.Value, out var cat)
            //        ? cat
            //        : null
            //}).ToList();

            //// Store in DataCenter
            //instance.AllCategories = new ObservableCollection<CategoryRecord>(categories);
            //instance.AllSubCategories = new ObservableCollection<SubCategoryRecord>(resolvedSubCats);
            //instance.AllTags = new ObservableCollection<TagRecord>(resolvedTags);

            //instance.RebuildLookup();
            //// Runs only after everything above has completed
            //instance.InitilizePropertyTreeDefinition();

            return instance;
        }
        public void RebuildLookup()
        {
            //Lookup.Categories.Clear();
            //Lookup.SubCategories.Clear();
            //Lookup.Tags.Clear();

            //foreach (var c in AllCategories) Lookup.Categories[c.Id] = c;
            //foreach (var s in AllSubCategories) Lookup.SubCategories[s.Id] = s;
            //foreach (var t in AllTags) Lookup.Tags[t.Id] = t;
        }
        public void InitilizePropertyTreeDefinition()
        {
            //PropertyTreeDef = new PropertyTreeDefinition();
        }

    
        public async Task LoadCategoriesAsync(ApiService apiService)
        {
            //var allCategories = await apiService.GetCategoriesAsync();
            //if (allCategories == null)
            //    allCategories = new List<CategoryRecord>();
            //AllCategories = new ObservableCollection<CategoryRecord>(allCategories);
        }
        public async Task LoadTagsAsync(ApiService apiService)
        {
            //var allTags = await apiService.GetTagsAsync();
            //if (allTags == null)
            //    allTags = new List<TagRecord>();
            //AllTags = new ObservableCollection<TagRecord>(allTags);
        }

    }
}
