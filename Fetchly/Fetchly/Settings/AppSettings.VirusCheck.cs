using Fetchly.Services;

namespace Fetchly.Settings
{
    public static partial class AppSettings
    {
        private const string VirusCheckKey = "VirusCheck", VirusProgramKey = "VirusProgram", VirusArgsKey = "VirusArgs";
        public const string DefaultVirusArgs = "\"{file}\"";

        /// <summary>How finished downloads are checked; Windows' antivirus by default, as browsers do.</summary>
        public static VirusCheckMode LoadVirusCheck()
        {
            var s = LoadAll();
            return (s.TryGetValue(VirusCheckKey, out var v) ? v : "") switch
            {
                "off" => VirusCheckMode.Off,
                "program" => VirusCheckMode.Program,
                _ => VirusCheckMode.Windows,
            };
        }

        public static void SaveVirusCheck(VirusCheckMode mode)
            => Save(VirusCheckKey, mode switch { VirusCheckMode.Off => "off", VirusCheckMode.Program => "program", _ => "windows" });

        public static string LoadVirusProgram() => LoadAll().TryGetValue(VirusProgramKey, out var v) ? v : "";
        public static void SaveVirusProgram(string path) => Save(VirusProgramKey, path.Trim());

        public static string LoadVirusArgs() => LoadAll().TryGetValue(VirusArgsKey, out var v) && v.Trim().Length > 0 ? v : DefaultVirusArgs;
        public static void SaveVirusArgs(string args) => Save(VirusArgsKey, args.Trim().Length > 0 ? args.Trim() : DefaultVirusArgs);
    }
}
