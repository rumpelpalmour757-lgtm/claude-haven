using System.Diagnostics;
using System.Buffers.Binary;
using System.Drawing;
using System.Globalization;
using System.IO.Pipes;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text;
using Microsoft.Win32.SafeHandles;

namespace Cage.Windows;

// A private, short-lived channel between the launcher and one account window.
// Never pass the address on the command line or on to a backend or WebView.
internal sealed class AccountPipe : IDisposable
{
    private const string Variable = "NATIVECAGE_ACCOUNT_PIPE";
    private const string Relay = "NATIVECAGE_BROWSER_PIPE";
    private const string Prefix = "NativeCage-Account-";
    private const int Limit = 32;
    // A zero-byte pipe quota can leave a Windows write pending until the
    // other message loop has actually posted its next read.
    private const int BufferSize = 4096;
    private readonly PipeStream pipe;
    private readonly SemaphoreSlim writing = new(1, 1);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool GetNamedPipeClientProcessId(SafePipeHandle pipe, out int pid);

    private AccountPipe(PipeStream pipe) => this.pipe = pipe;
    public void Dispose() => pipe.Dispose();

    internal static string? TakeAddress(bool browser = false)
    {
        var key = browser ? Relay : Variable;
        var value = Environment.GetEnvironmentVariable(key);
        Environment.SetEnvironmentVariable(key, null);
        return value;
    }

    internal static AccountPipe Create(ProcessStartInfo start, bool browser = false)
    {
        var name = Prefix + Guid.NewGuid().ToString("N");
        // A Windows named pipe can also be opened over SMB. CurrentUserOnly
        // replaces a custom server ACL, so grant the user explicitly here.
        using var identity = WindowsIdentity.GetCurrent();
        var user = identity.User ?? throw new IOException("无法确认当前用户");
        var security = new PipeSecurity();
        // CurrentUserOnly on the .NET client compares the token's default
        // owner. With elevation it may differ from User. The allow rule
        // below still belongs only to the launching user's SID.
        security.SetOwner(identity.Owner ?? throw new IOException("无法确认窗口通道所有者"));
        security.AddAccessRule(new PipeAccessRule(new SecurityIdentifier(WellKnownSidType.NetworkSid, null),
            PipeAccessRights.FullControl, AccessControlType.Deny));
        security.AddAccessRule(new PipeAccessRule(user, PipeAccessRights.FullControl, AccessControlType.Allow));
        var server = NamedPipeServerStreamAcl.Create(name, PipeDirection.InOut, 1, PipeTransmissionMode.Byte,
            PipeOptions.Asynchronous | PipeOptions.FirstPipeInstance, BufferSize, BufferSize, security);
        start.Environment[browser ? Relay : Variable] = FormattableString.Invariant($"{Environment.ProcessId}:{name}");
        return new AccountPipe(server);
    }

    internal async Task Accept(Process child, CancellationToken token)
    {
        var server = (NamedPipeServerStream)pipe;
        await server.WaitForConnectionAsync(token).ConfigureAwait(false);
        if (!GetNamedPipeClientProcessId(server.SafePipeHandle, out int pid) || pid != child.Id || child.HasExited)
        {
            Dispose();
            throw new IOException("账号窗口进程与启动的进程不符");
        }
    }

    internal static async Task<AccountPipe> Connect(string address, CancellationToken token)
    {
        var split = address.IndexOf(':');
        if (split is < 1 or > 10 || !int.TryParse(address.AsSpan(0, split), NumberStyles.None,
                CultureInfo.InvariantCulture, out int pid) || pid <= 0)
            throw new InvalidDataException("账号启动器进程号无效");
        var name = address[(split + 1)..];
        if (name.Length != Prefix.Length + 32 || !name.StartsWith(Prefix, StringComparison.Ordinal) ||
            !Guid.TryParseExact(name.AsSpan(Prefix.Length), "N", out _))
            throw new InvalidDataException("账号窗口连接地址无效");

        var client = new NamedPipeClientStream(".", name, PipeDirection.InOut,
            PipeOptions.Asynchronous | PipeOptions.CurrentUserOnly, TokenImpersonationLevel.Identification);
        try
        {
            await client.ConnectAsync(5000, token).ConfigureAwait(false);
            if (!CliUpdatePipe.GetNamedPipeServerProcessId(client.SafePipeHandle, out int peer) || peer != pid)
                throw new IOException("账号启动器进程号不符");
            using var parent = Process.GetProcessById(peer);
            if (!Backend.SameFile(Backend.ProcessImage(parent), Environment.ProcessPath!) || parent.HasExited)
                throw new IOException("账号启动器与当前应用不符");
            return new AccountPipe(client);
        }
        catch { client.Dispose(); throw; }
    }

    private static readonly UTF8Encoding StrictUtf8 = new(false, true);
    internal static string ValidateWorkspace(string path)
    {
        if (string.IsNullOrWhiteSpace(path) || path.Length < 4 || !char.IsAsciiLetter(path[0]) ||
            path[1] != ':' || path[2] != '\\' || path.IndexOf(':', 2) >= 0 || path.Any(char.IsControl) ||
            !Path.IsPathFullyQualified(path) || Path.GetFullPath(path) != path ||
            new DriveInfo(path[..3]).DriveType != DriveType.Fixed)
            throw new InvalidDataException("请选择本机磁盘中的项目文件夹。");
        // Check parents first. Looking up a descendant of a junction may
        // already take us off the fixed drive the user approved.
        var chain = new Stack<DirectoryInfo>();
        for (DirectoryInfo? dir = new(path); dir != null; dir = dir.Parent) chain.Push(dir);
        foreach (var dir in chain)
            if (!dir.Exists || (dir.Attributes & FileAttributes.ReparsePoint) != 0)
                throw new InvalidDataException("请选择真实存在的本机项目文件夹，路径中不能包含链接或目录联接。");
        return path;
    }

    // Used only immediately after a fixed "project" verb on a PID-verified
    // connection. The launcher serializes the entire command and response.
    internal async Task SendWorkspace(string workspace, CancellationToken token)
    {
        var bytes = StrictUtf8.GetBytes(ValidateWorkspace(workspace));
        if (bytes.Length > 65535) throw new IOException();
        byte[] header = new byte[2];
        BinaryPrimitives.WriteUInt16LittleEndian(header, (ushort)bytes.Length);
        await pipe.WriteAsync(header, token).ConfigureAwait(false);
        await pipe.WriteAsync(bytes, token).ConfigureAwait(false);
    }

    internal async Task<string> ReadWorkspace(CancellationToken token)
    {
        byte[] header = new byte[2];
        await pipe.ReadExactlyAsync(header, token).ConfigureAwait(false);
        byte[] data = new byte[BinaryPrimitives.ReadUInt16LittleEndian(header)];
        await pipe.ReadExactlyAsync(data, token).ConfigureAwait(false);
        return ValidateWorkspace(StrictUtf8.GetString(data));
    }

    internal async Task SendLink(string url, CancellationToken token)
    {
        var data = StrictUtf8.GetBytes(BrowserRelay.ValidateLink(url));
        if (data.Length > 2048) throw new InvalidDataException();
        byte[] header = new byte[2];
        BinaryPrimitives.WriteUInt16LittleEndian(header, (ushort)data.Length);
        await pipe.WriteAsync(header, token).ConfigureAwait(false);
        await pipe.WriteAsync(data, token).ConfigureAwait(false);
    }

    internal async Task<string> ReadLink(CancellationToken token)
    {
        byte[] header = new byte[2];
        await pipe.ReadExactlyAsync(header, token).ConfigureAwait(false);
        int length = BinaryPrimitives.ReadUInt16LittleEndian(header);
        if (length is < 1 or > 2048) throw new InvalidDataException();
        var data = new byte[length];
        await pipe.ReadExactlyAsync(data, token).ConfigureAwait(false);
        return BrowserRelay.ValidateLink(StrictUtf8.GetString(data));
    }

    internal static Rectangle Half(Rectangle bounds, bool left)
    {
        int middle = bounds.Left + bounds.Width / 2;
        return Rectangle.FromLTRB(left ? bounds.Left : middle, bounds.Top, left ? middle : bounds.Right, bounds.Bottom);
    }

    internal async Task SendBounds(Rectangle region, CancellationToken token)
    {
        byte[] frame = new byte[16];
        BinaryPrimitives.WriteInt32LittleEndian(frame, region.X);
        BinaryPrimitives.WriteInt32LittleEndian(frame.AsSpan(4), region.Y);
        BinaryPrimitives.WriteInt32LittleEndian(frame.AsSpan(8), region.Width);
        BinaryPrimitives.WriteInt32LittleEndian(frame.AsSpan(12), region.Height);
        await pipe.WriteAsync(frame, token).ConfigureAwait(false);
    }

    internal async Task<Rectangle> ReadBounds(CancellationToken token)
    {
        byte[] frame = new byte[16];
        await pipe.ReadExactlyAsync(frame, token).ConfigureAwait(false);
        return new Rectangle(BinaryPrimitives.ReadInt32LittleEndian(frame),
            BinaryPrimitives.ReadInt32LittleEndian(frame.AsSpan(4)),
            BinaryPrimitives.ReadInt32LittleEndian(frame.AsSpan(8)),
            BinaryPrimitives.ReadInt32LittleEndian(frame.AsSpan(12)));
    }

    // One reader per endpoint. Serialise status updates into length-prefixed
    // frames so a partial read, a malformed peer or an EOF cannot mimic "idle".
    internal async Task Send(string msg, CancellationToken token)
    {
        if (msg.Length is < 1 or > Limit || msg.Any(c => c is < ' ' or > '~'))
            throw new InvalidDataException("账号窗口消息无效");
        var frame = new byte[1 + msg.Length];
        frame[0] = (byte)msg.Length;
        Encoding.ASCII.GetBytes(msg, frame.AsSpan(1));
        await writing.WaitAsync(token).ConfigureAwait(false);
        try { await pipe.WriteAsync(frame, token).ConfigureAwait(false); }
        finally { writing.Release(); }
    }

    internal async Task<string> Read(CancellationToken token)
    {
        var buffer = new byte[Limit];
        await pipe.ReadExactlyAsync(buffer.AsMemory(0, 1), token).ConfigureAwait(false);
        int length = buffer[0];
        if (length is < 1 or > Limit) throw new InvalidDataException("账号窗口消息长度无效");
        await pipe.ReadExactlyAsync(buffer.AsMemory(0, length), token).ConfigureAwait(false);
        if (buffer.AsSpan(0, length).IndexOfAnyExceptInRange((byte)' ', (byte)'~') >= 0)
            throw new InvalidDataException("账号窗口消息内容无效");
        return Encoding.ASCII.GetString(buffer, 0, length);
    }
}
