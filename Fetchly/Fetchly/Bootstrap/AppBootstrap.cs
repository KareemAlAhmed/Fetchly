using System;
using System.IO; 
using CommunityToolkit.Mvvm.ComponentModel;
using Fetchly.ViewModels;
using Microsoft.Extensions.DependencyInjection;

namespace Fetchly.Bootstrap
{
    public static class AppBootstrap
    {
        public static IServiceProvider Build()
        {
            var services = new ServiceCollection();

            //SQLitePCL.Batteries_V2.Init();

            var dbPath = ResolveDatabasePath();

            //services.AddSingleton(_ => new BrowselyDatabase(dbPath));

            services.AddSingleton<MainViewModel>();
            //services.AddSingleton<CategoryRepository>();
            //services.AddSingleton<MediaRepository>();
            //services.AddSingleton<TagRepository>();
            //services.AddSingleton<LibraryFolderRepository>();

            //services.AddTransient<MediaContainerViewModel>();
            //services.AddTransient<HomePageViewModel>();
            //services.AddTransient<SettingsViewModel>();
            //services.AddSingleton<MainWindowViewModel>();

            services.AddSingleton(provider =>
                new Fetchly.Service.NavigationService(vmType =>
                    (ObservableObject)provider.GetRequiredService(vmType)));

            services.AddSingleton<Fetchly.Services.ThemeManager>();

            return services.BuildServiceProvider();
        }

        private static string ResolveDatabasePath()
        {
            var appDataFolder = Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                "Browsely");

            Directory.CreateDirectory(appDataFolder);

            return Path.Combine(appDataFolder, "browsely.db");
        }
    }
}