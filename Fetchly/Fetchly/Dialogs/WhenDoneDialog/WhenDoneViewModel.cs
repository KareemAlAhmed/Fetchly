using Avalonia.Media;
using Avalonia.Threading;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Fetchly.Controls;
using Fetchly.Services;
using System;

namespace Fetchly.Dialogs.WhenDoneDialog
{
    /// <summary>
    /// The last minute before Fetchly puts the computer to sleep, shuts it down or closes itself
    /// because every download finished: a countdown that can be cancelled, or skipped.
    /// </summary>
    public sealed partial class WhenDoneViewModel : ObservableObject
    {
        private readonly DispatcherTimer _timer;
        private bool _over;

        public WhenDoneViewModel(WhenDoneAction action, int seconds = 60)
        {
            Action = action;
            SecondsLeft = seconds;
            _timer = new DispatcherTimer(TimeSpan.FromSeconds(1), DispatcherPriority.Normal, (_, _) =>
            {
                if (--SecondsLeft <= 0) End(true);
            });
            _timer.Start();
        }

        /// <summary>Design-time sample.</summary>
        public WhenDoneViewModel() : this(WhenDoneAction.ShutDown) { _timer.Stop(); }

        public WhenDoneAction Action { get; }

        /// <summary>Raised once: true to go ahead, false when cancelled.</summary>
        public event Action<bool>? Finished;

        [ObservableProperty, NotifyPropertyChangedFor(nameof(Text))]
        public partial int SecondsLeft { get; set; }

        public string Title => Action switch
        {
            WhenDoneAction.Sleep => "Going to sleep",
            WhenDoneAction.ShutDown => "Shutting down",
            _ => "Closing Fetchly",
        };

        public Geometry Icon => Action == WhenDoneAction.Sleep ? Icons.Moon : Icons.Check;

        public string Text => (Action switch
        {
            WhenDoneAction.Sleep => "Your downloads have finished. The computer goes to sleep in {0} s.",
            WhenDoneAction.ShutDown => "Your downloads have finished. The computer shuts down in {0} s. Save your work in other programs, or cancel.",
            _ => "Your downloads have finished. Fetchly closes in {0} s.",
        }).Replace("{0}", SecondsLeft.ToString());

        public string NowLabel => Action switch
        {
            WhenDoneAction.Sleep => "Sleep now",
            WhenDoneAction.ShutDown => "Shut down now",
            _ => "Close now",
        };

        [RelayCommand] private void Cancel() => End(false);
        [RelayCommand] private void Now() => End(true);

        private void End(bool go)
        {
            if (_over) return;
            _over = true;
            _timer.Stop();
            Finished?.Invoke(go);
        }
    }
}
