 
using CommunityToolkit.Mvvm.ComponentModel;
using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Diagnostics;
using System.Linq;
using System.Text;
using System.Threading.Tasks;

namespace Fetchly.Service
{
    public partial class CommandManager : ObservableObject
    {
        private readonly DataCenter _dataCenter;
        public readonly ApiService _apiService;

        public CommandManager(DataCenter dataCenter, ApiService apiService)
        {
            _dataCenter = dataCenter;
            _apiService = apiService;
        }

        public async Task<DataModel> FetchDataCommandAsync()
        {
            //var data = await _apiService.GetDataAsync();
            //var filesData = await _apiService.GetFilesDataAsync();
            //_dataCenter.AllData.ReplaceAll(filesData);
 
            return null;
        }

        public async void FetchSourceFolderCommandAsync()
        {
       
            //var sourceFolder = await _apiService.GetSourceFoldersAsync();

            //_dataCenter.AllSourceFolder.ReplaceAll(sourceFolder);
  
        }
    }
}
