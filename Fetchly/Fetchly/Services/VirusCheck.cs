using System;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Services
{
    /// <summary>How finished downloads are checked for viruses.</summary>
    public enum VirusCheckMode { Off, Windows, Program }

    public enum VirusVerdict { Clean, Threat, Removed, Failed }

    /// <summary>What a check found, in words for the list and the "Download complete" window.</summary>
    public sealed record VirusResult(VirusVerdict Verdict, string Text);

    /// <summary>
    /// Checks a finished download, as browsers do. "Windows" hands the file to Windows'
    /// Attachment Manager (IAttachmentExecute::Save): it asks the installed antivirus to scan
    /// it, and marks it as downloaded from the internet, so SmartScreen and Office warn before
    /// it is run or edited. "Program" runs a scanner of the user's choice with the file.
    /// </summary>
    public static class VirusCheck
    {
        /// <summary>Files that run code, or hold files that do: they wait for the check before
        /// "Open". A video or a song opens at once while it is checked.</summary>
        public static bool IsRisky(string path) => Path.GetExtension(path).ToLowerInvariant() is
            ".exe" or ".msi" or ".msix" or ".appx" or ".bat" or ".cmd" or ".com" or ".scr" or ".pif" or ".ps1" or ".vbs" or ".vbe"
            or ".js" or ".jse" or ".wsf" or ".hta" or ".lnk" or ".jar" or ".dll" or ".reg" or ".cpl" or ".apk"
            or ".zip" or ".rar" or ".7z" or ".tar" or ".gz" or ".iso" or ".img" or ".vhd" or ".vhdx"
            or ".docm" or ".xlsm" or ".pptm";

        public static Task<VirusResult> CheckAsync(VirusCheckMode mode, string path, string? page, string program, string args, CancellationToken ct)
            => mode switch
            {
                VirusCheckMode.Windows => WithWindowsAsync(path, page),
                VirusCheckMode.Program => WithProgramAsync(path, page, program, args, ct),
                _ => Task.FromResult(new VirusResult(VirusVerdict.Clean, "")),
            };

        // ── Windows' Attachment Manager ──

        // Fetchly's own id with the Attachment Manager (it keeps per-program choices under it).
        private static Guid ClientGuid = new("5b8f0a8e-3c1d-4f7a-9a43-2f6c1e7d9b20");

        private const int E_FAIL = unchecked((int)0x80004005);
        private const int INET_E_SECURITY_PROBLEM = unchecked((int)0x800C000E);

        private static Task<VirusResult> WithWindowsAsync(string path, string? page)
        {
            var done = new TaskCompletionSource<VirusResult>(TaskCreationOptions.RunContinuationsAsynchronously);
            // The Attachment Manager is an apartment-threaded COM object: it gets a thread of its own.
            var t = new Thread(() =>
            {
                try { done.SetResult(SaveWithAttachmentManager(path, page)); }
                catch (Exception ex) { done.SetResult(new VirusResult(VirusVerdict.Failed, "The virus check could not run: " + ex.Message)); }
            }) { IsBackground = true, Name = "Virus check" };
            t.SetApartmentState(ApartmentState.STA);
            t.Start();
            return done.Task;
        }

        private static VirusResult SaveWithAttachmentManager(string path, string? page)
        {
            if (!File.Exists(path)) return new VirusResult(VirusVerdict.Removed, "The file is gone: it was removed before it could be checked.");
            var ae = (IAttachmentExecute)new AttachmentServices();
            try
            {
                ae.SetClientTitle("Fetchly");
                ae.SetClientGuid(ref ClientGuid);
                ae.SetLocalPath(path);
                // Where it came from: the page's address, or "the internet" when it is not known.
                ae.SetSource(string.IsNullOrEmpty(page) ? "about:internet" : page);
                if (!string.IsNullOrEmpty(page)) ae.SetReferrer(page);
                var hr = ae.Save();
                var gone = !File.Exists(path);
                if (hr >= 0)
                    return gone
                        ? new VirusResult(VirusVerdict.Removed, "Your antivirus removed the file.")
                        : new VirusResult(VirusVerdict.Clean, "Checked for viruses: nothing found.");
                // As browsers read it: a failure is the antivirus finding something, or Windows' policy blocking the file.
                if (hr == INET_E_SECURITY_PROBLEM)
                    return new VirusResult(VirusVerdict.Threat, "Windows blocked this file: its security settings do not allow files like it from the internet.");
                if (gone)
                    return new VirusResult(VirusVerdict.Removed, "Your antivirus found a threat and removed the file.");
                if (hr == E_FAIL)
                    return new VirusResult(VirusVerdict.Threat, "Your antivirus found a threat in this file. Do not open it.");
                return new VirusResult(VirusVerdict.Failed, $"The virus check could not finish (Windows said 0x{hr:X8}).");
            }
            finally { Marshal.ReleaseComObject(ae); }
        }

        [ComImport, Guid("4125DD96-E03A-4103-8F70-E0597D803B9C")]
        private class AttachmentServices { }

        [ComImport, Guid("73DB1241-1E85-4581-8E4F-A81E1D0F8C57"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
        private interface IAttachmentExecute
        {
            [PreserveSig] int SetClientTitle([MarshalAs(UnmanagedType.LPWStr)] string title);
            [PreserveSig] int SetClientGuid(ref Guid guid);
            [PreserveSig] int SetLocalPath([MarshalAs(UnmanagedType.LPWStr)] string localPath);
            [PreserveSig] int SetFileName([MarshalAs(UnmanagedType.LPWStr)] string fileName);
            [PreserveSig] int SetSource([MarshalAs(UnmanagedType.LPWStr)] string source);
            [PreserveSig] int SetReferrer([MarshalAs(UnmanagedType.LPWStr)] string referrer);
            [PreserveSig] int CheckPolicy();
            [PreserveSig] int Prompt(IntPtr hwnd, int prompt, out int action);
            [PreserveSig] int Save();
            [PreserveSig] int Execute(IntPtr hwnd, [MarshalAs(UnmanagedType.LPWStr)] string verb, out IntPtr process);
            [PreserveSig] int SaveWithUI(IntPtr hwnd);
            [PreserveSig] int ClearClientState();
        }

        // ── A scanner program of the user's choice ──

        /// <summary>The arguments with {file} replaced by the file's path. Without {file}, the path
        /// goes last, in quotes.</summary>
        public static string Arguments(string template, string path)
        {
            template = (template ?? "").Trim();
            return template.Contains("{file}", StringComparison.OrdinalIgnoreCase)
                ? template.Replace("{file}", path, StringComparison.OrdinalIgnoreCase)
                : (template + " \"" + path + "\"").Trim();
        }

        /// <summary>
        /// Marks the file as downloaded from the internet (the Zone.Identifier stream browsers write),
        /// so Windows warns before an unknown program runs. The Attachment Manager does this itself;
        /// with a scanner of the user's choice Fetchly writes it. Not possible off NTFS (a USB stick
        /// with FAT32): then there is simply no mark.
        /// </summary>
        public static void MarkFromInternet(string path, string? page)
        {
            var mark = "[ZoneTransfer]\r\nZoneId=3\r\n";
            if (!string.IsNullOrEmpty(page)) mark += $"ReferrerUrl={page}\r\nHostUrl={page}\r\n";
            try { File.WriteAllText(path + ":Zone.Identifier", mark); }
            catch (Exception) { /* no alternate streams on this drive */ }
        }

        private static async Task<VirusResult> WithProgramAsync(string path, string? page, string program, string args, CancellationToken ct)
        {
            if (string.IsNullOrWhiteSpace(program)) return new VirusResult(VirusVerdict.Failed, "Not checked for viruses: choose the scanner program in Settings.");
            if (!File.Exists(program)) return new VirusResult(VirusVerdict.Failed, "Not checked for viruses: the scanner set in Settings is not there any more: " + program);
            if (!File.Exists(path)) return new VirusResult(VirusVerdict.Removed, "The file is gone: it was removed before it could be checked.");
            MarkFromInternet(path, page);
            var psi = new ProcessStartInfo(program, Arguments(args, path))
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                WorkingDirectory = Path.GetDirectoryName(path)!,
            };
            using var p = Process.Start(psi);
            if (p == null) return new VirusResult(VirusVerdict.Failed, "The virus scanner did not start.");
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
            timeout.CancelAfter(TimeSpan.FromMinutes(15));
            try { await p.WaitForExitAsync(timeout.Token); }
            catch (OperationCanceledException)
            {
                try { p.Kill(entireProcessTree: true); } catch (Exception) { }
                return new VirusResult(VirusVerdict.Failed, "The virus scanner did not finish within 15 minutes.");
            }
            var name = Path.GetFileNameWithoutExtension(program);
            if (!File.Exists(path)) return new VirusResult(VirusVerdict.Removed, $"{name} removed the file.");
            return p.ExitCode == 0
                ? new VirusResult(VirusVerdict.Clean, $"Checked with {name}: nothing found.")
                : new VirusResult(VirusVerdict.Threat, $"{name} reported a problem with this file (exit code {p.ExitCode}). Look at its report before opening it.");
        }
    }
}
