using Avalonia.Controls.Templates;
using System;
using System.Windows.Input;

namespace Fetchly.Controls.CustomControls
{
    // Stores the command directly, no binding. (Plain class: it never needed to be a DependencyObject.)
    public class TableAction
    {
        public ICommand? Command { get; set; }
        public IDataTemplate? ButtonTemplate { get; set; }
        public string Tooltip { get; set; } = string.Empty;
        public Func<object, object>? CommandParameterSelector { get; set; }
    }
}
