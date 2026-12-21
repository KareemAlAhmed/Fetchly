using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Services;
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;

namespace Fetchly.Dialogs.ConvertDialog
{
    /// <summary>A format the file can be turned into, with what it is good for.</summary>
    public sealed record ConvertOption(ConvertTarget Target, string Label, string Hint);

    /// <summary>
    /// Convert, like XDM's: pick MP3, M4A or MP4, watch the progress, then open the new file.
    /// The original stays. Closing the window while it converts stops it.
    /// </summary>
    public sealed partial class ConvertViewModel : ObservableObject
    {
        private readonly string _input;
        private MediaInfo? _info;
        private CancellationTokenSource? _cts;

        public ConvertViewModel(string input)
        {
            _input = input;
            FileName = Path.GetFileName(input);
        }

        /// <summary>Design-time sample.</summary>
        public ConvertViewModel() : this(@"C:\Users\me\Downloads\Fetchly\Video\Some video [1080p].webm")
        {
            Options = AllOptions;
            Selected = Options[0];
            Status = "";
        }

        public event Action? Closed;

        public string FileName { get; }

        private static readonly ConvertOption[] AllOptions =
        {
            new(ConvertTarget.Mp3, "MP3 audio", "The sound only, for music players, phones and cars. About 190 kbps."),
            new(ConvertTarget.M4a, "M4A audio", "The sound only, a little smaller than MP3 at the same quality; copied without loss when it can be."),
            new(ConvertTarget.Mp4, "MP4 video", "Plays on any phone, TV or editor (H.264). Quick when the picture is H.264 already; otherwise it takes a while."),
        };

        [ObservableProperty] public partial IReadOnlyList<ConvertOption> Options { get; set; } = Array.Empty<ConvertOption>();
        [ObservableProperty, NotifyCanExecuteChangedFor(nameof(ConvertCommand))] public partial ConvertOption? Selected { get; set; }

        [ObservableProperty, NotifyPropertyChangedFor(nameof(IsIdle)), NotifyCanExecuteChangedFor(nameof(ConvertCommand))]
        public partial bool IsBusy { get; set; }
        public bool IsIdle => !IsBusy && !IsDone;

        [ObservableProperty, NotifyPropertyChangedFor(nameof(IsIdle))] public partial bool IsDone { get; set; }
        [ObservableProperty] public partial double Percent { get; set; }
        [ObservableProperty] public partial string Status { get; set; } = "Reading the file…";
        [ObservableProperty] public partial bool IsError { get; set; }
        [ObservableProperty] public partial string? Output { get; set; }

        /// <summary>Reads the file to offer only what fits: no MP4 from a sound-only file.</summary>
        public async Task LoadAsync()
        {
            if (Converter.Ffmpeg() is not { } ffmpeg) { Fail("ffmpeg is missing from Fetchly's folder. Reinstall Fetchly to get it back."); return; }
            if (!File.Exists(_input)) { Fail("The file is no longer there (moved or deleted)."); return; }
            try
            {
                _info = await Converter.ProbeAsync(ffmpeg, _input, CancellationToken.None);
                Options = AllOptions.Where(o => _info.HasAudio || o.Target == ConvertTarget.Mp4)
                                    .Where(o => _info.HasVideo || o.Target != ConvertTarget.Mp4)
                                    .ToArray();
                Selected = Options.FirstOrDefault();
                Status = Options.Count == 0 ? "There is nothing in this file to convert." : "";
            }
            catch (Exception ex) { Fail(ex.Message); }
        }

        private void Fail(string message)
        {
            IsError = true;
            Status = message;
        }

        private bool CanConvert() => !IsBusy && !IsDone && Selected != null && _info != null;

        [RelayCommand(CanExecute = nameof(CanConvert))]
        private async Task Convert()
        {
            if (Selected is not { } pick || _info is not { } info || Converter.Ffmpeg() is not { } ffmpeg) return;
            var output = Converter.OutputPath(_input, pick.Target);
            IsBusy = true;
            IsError = false;
            Percent = 0;
            Status = $"Converting to {pick.Label}…";
            _cts = new CancellationTokenSource();
            try
            {
                var progress = new Progress<double>(p =>
                {
                    if (IsDone || !IsBusy) return;   // a late report must not cover "Done"
                    Percent = p;
                    Status = $"Converting to {pick.Label}… {p:0}%";
                });
                await Converter.ConvertAsync(ffmpeg, _input, output, info, pick.Target, progress, _cts.Token);
                Output = output;
                IsDone = true;
                Status = "Done: " + Path.GetFileName(output);
            }
            catch (OperationCanceledException) { Status = "Stopped. Nothing was saved."; }
            catch (Exception ex) { Fail(ex.Message); }
            finally { IsBusy = false; }
        }

        [RelayCommand]
        private void Cancel()
        {
            if (IsBusy) _cts?.Cancel();
            else Closed?.Invoke();
        }

        /// <summary>Stops a conversion that is still running (the window is closing).</summary>
        public void Stop() => _cts?.Cancel();

        [RelayCommand]
        private void Open()
        {
            if (Output == null) return;
            try { Process.Start(new ProcessStartInfo(Output) { UseShellExecute = true })?.Dispose(); } catch (Exception ex) { Fail(ex.Message); }
            Closed?.Invoke();
        }

        [RelayCommand]
        private void ShowInFolder()
        {
            if (Output == null) return;
            try { Process.Start(new ProcessStartInfo("explorer.exe", $"/select,\"{Output}\"") { UseShellExecute = false })?.Dispose(); } catch (Exception ex) { Fail(ex.Message); }
            Closed?.Invoke();
        }
    }
}
