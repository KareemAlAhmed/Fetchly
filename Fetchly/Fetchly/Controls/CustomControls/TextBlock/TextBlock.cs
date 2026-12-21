using Avalonia.Controls;

namespace Fetchly.Controls.CustomControls
{
    /// <summary>
    /// Underlined label box. Now a ContentControl (a UserControl can't redefine
    /// "Content" in Avalonia), so `Content="..."` in XAML keeps working.
    /// Template lives in Themes/CustomControls.axaml.
    /// </summary>
    public class TextBlock : ContentControl
    {
    }
}
