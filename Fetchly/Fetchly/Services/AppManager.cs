
using CommunityToolkit.Mvvm.ComponentModel;
using System;
using System.Collections.Generic;
using System.Linq;
using System.Text;
using System.Threading.Tasks;

namespace Fetchly.Service
{
    public partial class AppManager : ObservableObject
    {
        public DataCenter DataCenter;
        public CommandManager CommandsManager;
        //public DetailOverlayManager DetailOverlay;
        public ApiService apiService;
        public  NavigationService navService;
        private AppManager(DataCenter dataCenter, CommandManager commandsManager, NavigationService nav,ApiService apiService)
        {
            DataCenter = dataCenter;
            CommandsManager = commandsManager;
            //DetailOverlay = new DetailOverlayManager();
            this.apiService = apiService;
            navService = nav;
        }
        public static async Task<AppManager> CreateAsync(NavigationService nav)
        {
            var apiService = new ApiService(); 
            var dataCenter = await DataCenter.CreateAsync(apiService);

            var commandsManager = new CommandManager(dataCenter, apiService);
            return new AppManager(dataCenter, commandsManager, nav, apiService);
        }
    }
}
