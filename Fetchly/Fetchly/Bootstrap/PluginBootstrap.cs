using Microsoft.Extensions.DependencyInjection;
//using Browsely.PluginContracts;
//using Browsely.PluginContracts.Ai;
//using Browsely.PluginContracts.Cloud;
//using Browsely.Configuration;

namespace Browsely.Bootstrap{
	public static class PluginBootstrap
	{
		//public static void RegisterPlugins(IServiceCollection services, PluginPathConfig paths)
		//{
		//	// AI
		//	//var aiPlugins = PluginLoader.LoadPlugins<IAiProviderPlugin>(paths.Ai);
		//	//foreach (var plugin in aiPlugins)
		//	//	services.AddSingleton(typeof(IAiProviderPlugin), plugin);

		//	//// Cloud
		//	//var cloudPlugins = PluginLoader.LoadPlugins<ICloudProviderPlugin>(paths.Cloud);
		//	//foreach (var plugin in cloudPlugins)
		//	//	services.AddSingleton(typeof(ICloudProviderPlugin), plugin);

		//	//// Translation
		//	//var translationPlugins = PluginLoader.LoadPlugins<ITranslationProviderPlugin>(paths.Translation);
		//	//foreach (var plugin in translationPlugins)
		//	//	services.AddSingleton(typeof(ITranslationProviderPlugin), plugin);

		//	//// Storage
		//	//var storagePlugins = PluginLoader.LoadPlugins<IStorageProviderPlugin>(paths.Storage);
		//	//foreach (var plugin in storagePlugins)
		//	//	services.AddSingleton(typeof(IStorageProviderPlugin), plugin);

		//	//// Import/Export
		//	//foreach (var plugin in PluginLoader.LoadPlugins<IImportExportProviderPlugin>(paths.ImportExport))
		//	//	services.AddSingleton(typeof(IImportExportProviderPlugin), plugin);
		//}
	}
}
