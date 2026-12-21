using CommunityToolkit.Mvvm.ComponentModel;
using System;
using System.Collections.Generic;
using System.Linq;
using System.Text;
using System.Threading.Tasks;

namespace Fetchly.Service
{
    public partial class NavigationService : ObservableObject
    {
        [ObservableProperty]
        private ObservableObject _currentView;

        private readonly Func<Type, ObservableObject> _viewModelFactory;

        public NavigationService(Func<Type, ObservableObject> viewModelFactory)
        {
            _viewModelFactory = viewModelFactory;
        }

        public void NavigateTo<TViewModel>() where TViewModel : ObservableObject
        {
            //CurrentView = _viewModelFactory(typeof(TViewModel));
        }
    }
}
