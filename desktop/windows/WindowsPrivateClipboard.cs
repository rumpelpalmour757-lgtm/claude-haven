using System.Runtime.InteropServices;

namespace Cage.Windows;

// Use raw HGLOBAL data: Windows expects DWORD policy flags, not serialized
// managed objects. Never fall back to an unmarked Clipboard.SetText on error.
internal sealed class WindowsPrivateClipboard : IPrivateClipboard
{
    [DllImport("user32.dll")] private static extern bool OpenClipboard(nint window);
    [DllImport("user32.dll")] private static extern bool CloseClipboard();
    [DllImport("user32.dll")] private static extern bool EmptyClipboard();
    [DllImport("user32.dll")] private static extern nint GetClipboardOwner();
    [DllImport("user32.dll")] private static extern nint GetForegroundWindow();
    [DllImport("user32.dll")] private static extern uint GetClipboardSequenceNumber();
    [DllImport("user32.dll")] private static extern bool IsClipboardFormatAvailable(uint format);
    [DllImport("user32.dll")] private static extern nint SetClipboardData(uint format, nint memory);
    [DllImport("user32.dll")] private static extern nint GetClipboardData(uint format);
    [DllImport("kernel32.dll")] private static extern nint GlobalAlloc(uint flags, nuint size);
    [DllImport("kernel32.dll")] private static extern nint GlobalFree(nint memory);
    [DllImport("kernel32.dll")] private static extern nint GlobalLock(nint memory);
    [DllImport("kernel32.dll")] private static extern bool GlobalUnlock(nint memory);
    [DllImport("kernel32.dll")] private static extern nuint GlobalSize(nint memory);

    public uint Revision => GetClipboardSequenceNumber();
    public nint Foreground => GetForegroundWindow();
    public nint Owner => GetClipboardOwner();
    public bool Open(nint window) => OpenClipboard(window);
    public void Close() => CloseClipboard();
    public void Clear()
    {
        if (!EmptyClipboard()) throw new ExternalException("无法清空剪贴板");
    }

    private static uint Id(string name) => (uint)DataFormats.GetFormat(name).Id;
    public bool Has(string format) => IsClipboardFormatAvailable(Id(format));
    public bool OptedOut(string format)
    {
        if (!Has(format)) return false;
        if (!Open(0)) return true;
        try
        {
            var memory = GetClipboardData(Id(format));
            if (memory == 0 || GlobalSize(memory) < sizeof(int)) return true;
            var data = GlobalLock(memory);
            if (data == 0) return true;
            try { return Marshal.ReadInt32(data) == 0; }
            finally { GlobalUnlock(memory); }
        }
        finally { Close(); }
    }

    public void SetZero(string format) => Publish(Id(format), null);
    public void SetText(string text) => Publish(13 /* CF_UNICODETEXT */, text);

    private static void Publish(uint format, string? text)
    {
        const uint moveableZeroed = 0x0042; // GMEM_MOVEABLE | GMEM_ZEROINIT
        nuint size = text == null ? sizeof(int) : checked((nuint)(text.Length + 1) * 2);
        var memory = GlobalAlloc(moveableZeroed, size);
        if (memory == 0) throw new OutOfMemoryException();
        try
        {
            if (text != null)
            {
                var data = GlobalLock(memory);
                if (data == 0) throw new ExternalException("无法准备剪贴板");
                try
                {
                    // Copy directly from the immutable input. The pre-zeroed
                    // last UTF-16 word terminates the string.
                    for (var i = 0; i < text.Length; i++) Marshal.WriteInt16(data, 2 * i, unchecked((short)text[i]));
                }
                finally { GlobalUnlock(memory); }
            }
            if (SetClipboardData(format, memory) == 0) throw new ExternalException("无法写入受保护的剪贴板");
            memory = 0; // The system now owns this allocation.
        }
        finally
        {
            if (memory != 0)
            {
                if (text != null && GlobalLock(memory) is var raw && raw != 0)
                {
                    for (var i = 0; i < text.Length; i++) Marshal.WriteInt16(raw, 2 * i, 0);
                    GlobalUnlock(memory);
                }
                GlobalFree(memory);
            }
        }
    }
}
