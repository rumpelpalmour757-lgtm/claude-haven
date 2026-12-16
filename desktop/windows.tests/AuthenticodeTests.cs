using System.Runtime.InteropServices;
using Cage.Windows;

static class AuthenticodeTests
{
    private static string? FindEmbeddedSignedBinary()
    {
        var runtimeDir = RuntimeEnvironment.GetRuntimeDirectory();
        var candidates = new List<string>
        {
            Path.Combine(runtimeDir, "coreclr.dll"),
            Path.Combine(runtimeDir, "clrjit.dll"),
        };
        var root = Directory.GetParent(Path.TrimEndingDirectorySeparator(runtimeDir))?.Parent?.Parent;
        if (root != null) candidates.Insert(0, Path.Combine(root.FullName, "dotnet.exe"));
        return candidates.FirstOrDefault(File.Exists);
    }

    public static void Run()
    {
        var assertions = 0;
        void Check(bool condition, string message) { assertions++; if (!condition) throw new Exception(message); }

        // 1. Embedded Authenticode-signed binary passes handle-pinned WinVerifyTrust + cert extraction.
        var signedSource = FindEmbeddedSignedBinary();
        Check(signedSource != null, "expected an embedded Authenticode-signed .NET runtime binary");
        var tempCopy = Path.Combine(Path.GetTempPath(), "cage-auth-signed-" + Guid.NewGuid().ToString("N") + Path.GetExtension(signedSource!));
        try
        {
            File.Copy(signedSource!, tempCopy);
            var publisher = Authenticode.Publisher(tempCopy);
            Check(publisher.Length == 64 && publisher.All(char.IsAsciiHexDigitUpper), "signed binary must yield a 64-char SHA-256 publisher key");
            Authenticode.SamePublisher(tempCopy, publisher);

            // 2. Mismatched publisher key is rejected.
            var rejectedMismatch = false;
            try { Authenticode.SamePublisher(tempCopy, new string('0', 64)); }
            catch (IOException) { rejectedMismatch = true; }
            Check(rejectedMismatch, "mismatched publisher key must be rejected");
        }
        finally
        {
            try { File.Delete(tempCopy); } catch { }
        }

        // 3. Unsigned file is rejected cleanly through the locked handle path.
        var tempUnsigned = Path.Combine(Path.GetTempPath(), "cage-auth-unsigned-" + Guid.NewGuid().ToString("N") + ".exe");
        try
        {
            File.WriteAllBytes(tempUnsigned, [0x4D, 0x5A, 0x90, 0x00]);
            var rejectedUnsigned = false;
            try { _ = Authenticode.Publisher(tempUnsigned); }
            catch (IOException error) { rejectedUnsigned = error.Message.Contains("Windows 无法验证安装包签名", StringComparison.Ordinal); }
            Check(rejectedUnsigned, "unsigned file must fail WinVerifyTrust with verification error");
        }
        finally
        {
            try { File.Delete(tempUnsigned); } catch { }
        }

        // 4. OwnPublisher opens the running executable without sharing violation.
        var ownSignatureChecked = false;
        try
        {
            _ = Authenticode.OwnPublisher();
            ownSignatureChecked = true;
        }
        catch (IOException error)
        {
            ownSignatureChecked = error.Message.Contains("当前 Windows 程序签名无法验证", StringComparison.Ordinal);
        }
        Check(ownSignatureChecked, "OwnPublisher must open running executable without sharing violation");

        Console.WriteLine($"Windows Authenticode handle-pinning tests: {assertions} checks passed.");
    }
}
