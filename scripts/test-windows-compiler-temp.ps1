#requires -Version 5.1
# Windows PowerShell compiles the verified-deletion type with csc.exe. When
# TEMP is outside the ANSI code page, Compiler-TemporaryFolder makes a private
# folder under %SystemRoot%\Temp instead. Check that folder as a standard user:
# the branch is taken, the folder is the user's alone, another ordinary user
# can neither read nor write it, and a failure never removes a folder that
# existed before. Two throwaway local accounts are created for this test and
# removed at the end; they are never members of Administrators.
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { Write-Output 'Compiler temporary folder: not Windows, skipped.'; exit 0 }
if ($PSVersionTable.PSEdition -ne 'Desktop') { throw 'Run this test with Windows PowerShell, which takes the compiler folder branch.' }
$principal = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (!$principal.IsInRole([Security.Principal.SecurityIdentifier]::new('S-1-5-32-544'))) { throw 'Creating the test accounts needs an elevated runner.' }

$checks = 0
function Check([bool]$Value, [string]$Message) {
    if (!$Value) { throw $Message }
    $script:checks++
}

# Load the helper's own functions, not a copy, so the test runs the shipped code.
$helper = (Resolve-Path (Join-Path $PSScriptRoot '../packaging/windows/installation-files.ps1')).Path
$tokens = $null; $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($helper, [ref]$tokens, [ref]$errors)
Check ($errors.Count -eq 0) 'The installation helper does not parse.'
$names = @('Get-InstallDirectoryAcl', 'Assert-InstallOwner', 'New-InstallAcl', 'New-PrivateInstallDirectory', 'Test-AnsiPath', 'Compiler-TemporaryFolder')
$definitions = @($ast.FindAll({ param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $names -contains $node.Name }, $false))
Check ($definitions.Count -eq $names.Count) 'The installation helper no longer defines every function this test loads.'
$source = ($definitions | ForEach-Object { $_.Extent.Text }) -join "`n"
$randomName = "[guid]::NewGuid().ToString('N')"
Check (([regex]::Matches($source, [regex]::Escape($randomName))).Count -eq 1) 'Compiler-TemporaryFolder no longer names its folder with one random GUID.'
# The second copy takes the folder name from the test, so a failure can be
# aimed at a folder that already exists. Nothing else in it changes.
$shipped = [ScriptBlock]::Create($source)
$named = [ScriptBlock]::Create($source.Replace($randomName, '$script:FolderName'))
. $shipped

Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Security;
public static class CageCompilerTempLogon {
    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool LogonUserW(string user, string domain, IntPtr password, int type, int provider, out IntPtr token);
    [DllImport("kernel32.dll")]
    public static extern bool CloseHandle(IntPtr handle);
    public static IntPtr Logon(string user, SecureString password, int type) {
        IntPtr text = Marshal.SecureStringToGlobalAllocUnicode(password);
        try {
            IntPtr token;
            if (!LogonUserW(user, ".", text, type, 0, out token)) throw new Win32Exception();
            return token;
        } finally { Marshal.ZeroFreeGlobalAllocUnicode(text); }
    }
}
'@

function New-TestAccount([string]$Name) {
    $alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
    $bytes = [byte[]]::new(24)
    [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    $password = [Security.SecureString]::new()
    foreach ($character in ('Aa1!' + -join ($bytes | ForEach-Object { $alphabet[$_ % $alphabet.Length] })).ToCharArray()) { $password.AppendChar($character) }
    $password.MakeReadOnly()
    $account = New-LocalUser -Name $Name -Password $password -AccountNeverExpires -PasswordNeverExpires -UserMayNotChangePassword -Description 'Temporary compiler-folder test account'
    try { Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $account } catch [Microsoft.PowerShell.Commands.MemberExistsException] { }
    return [pscustomobject]@{ Name = $Name; Password = $password; Sid = $account.SID.Value }
}

$script:logonType = $null
function Invoke-As($Account, [scriptblock]$Action) {
    # Interactive logon first, as an installer runs; network logon if the
    # runner image does not allow local logon for ordinary accounts.
    $token = [IntPtr]::Zero
    foreach ($type in @(2, 3)) {
        try { $token = [CageCompilerTempLogon]::Logon($Account.Name, $Account.Password, $type); $script:logonType = $type; break } catch { }
    }
    if ($token -eq [IntPtr]::Zero) { throw "Could not sign in the test account $($Account.Name)." }
    try {
        $context = [Security.Principal.WindowsIdentity]::new($token).Impersonate()
        try {
            if ([Security.Principal.WindowsIdentity]::GetCurrent().User.Value -ne $Account.Sid) { throw 'The test is not running as the test account.' }
            & $Action
        } finally { $context.Undo() }
    } finally { [void][CageCompilerTempLogon]::CloseHandle($token) }
}

function Test-Denied([scriptblock]$Action) {
    try { & $Action; return $false } catch [UnauthorizedAccessException] { return $true } catch {
        if ($_.Exception.InnerException -is [UnauthorizedAccessException]) { return $true }
        throw
    }
}

$suffix = -join ((Get-Random -Count 6 -InputObject ([char[]]'abcdefghijkmnpqrstuvwxyz23456789')))
$owner = $null; $other = $null
$leftovers = [Collections.Generic.List[string]]::new()
$savedTemporary = $env:TMP, $env:TEMP
try {
    $owner = New-TestAccount ('hvct-a-' + $suffix)
    $other = New-TestAccount ('hvct-b-' + $suffix)
    # No ANSI code page encodes this name, as with a user name in another script.
    $env:TMP = $env:TEMP = Join-Path $env:SystemDrive ('cage-test-temp-' + [char]::ConvertFromUtf32(0x1F600))
    Check (!(Test-AnsiPath ([IO.Path]::GetTempPath()))) 'The test temporary path is representable in the ANSI code page.'
    $systemTemp = Join-Path $env:SystemRoot 'Temp'
    $pattern = '^' + [regex]::Escape($systemTemp) + '\\cage-[0-9a-f]{32}$'

    # 1. A standard user takes the private-folder branch.
    $standard = Invoke-As $owner { ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.SecurityIdentifier]::new('S-1-5-32-544')) }
    Check (!$standard) 'The first test account is an administrator.'
    $folder = Invoke-As $owner { Compiler-TemporaryFolder }
    Check ($folder -and $folder.created -and $folder.path -match $pattern) 'A standard user with a non-ANSI TEMP did not get a private folder under the system temporary folder.'
    $leftovers.Add($folder.path)
    Check ([IO.Directory]::Exists($folder.path)) 'The private compiler folder does not exist.'

    # 2. The folder is the user's: owner, protected DACL, exactly three rules.
    $acl = [IO.DirectoryInfo]::new($folder.path).GetAccessControl([Security.AccessControl.AccessControlSections]'Owner,Access')
    Check ($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -eq $owner.Sid) 'The private compiler folder is not owned by the user who made it.'
    Check ($acl.AreAccessRulesProtected) 'The private compiler folder still inherits rules from the system temporary folder.'
    $rules = @($acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier]))
    $expected = @($owner.Sid, 'S-1-5-18', 'S-1-5-32-544')
    Check ($rules.Count -eq 3 -and !(Compare-Object $expected @($rules | ForEach-Object { $_.IdentityReference.Value }))) 'The private compiler folder grants someone other than the user, SYSTEM and Administrators.'
    foreach ($rule in $rules) {
        Check (!$rule.IsInherited -and $rule.AccessControlType -eq 'Allow' -and $rule.FileSystemRights -eq [Security.AccessControl.FileSystemRights]::FullControl) 'A private compiler folder rule is not the installer rule.'
    }

    # 3. The user can work in it; another ordinary user cannot read or write it.
    $work = Join-Path $folder.path 'compiler-output.tmp'
    Invoke-As $owner { [IO.File]::WriteAllText($work, 'fictional compiler output'); [void][IO.Directory]::GetFiles($folder.path) }
    $denied = Invoke-As $other {
        [pscustomobject]@{
            List = Test-Denied { [void][IO.Directory]::GetFiles($folder.path) }
            Read = Test-Denied { [void][IO.File]::ReadAllText($work) }
            Write = Test-Denied { [IO.File]::WriteAllText((Join-Path $folder.path 'planted.dll'), 'fictional') }
            Replace = Test-Denied { [IO.File]::WriteAllText($work, 'fictional replacement') }
            Folder = Test-Denied { [void][IO.Directory]::CreateDirectory((Join-Path $folder.path 'planted')) }
            Permissions = Test-Denied { [void][IO.DirectoryInfo]::new($folder.path).GetAccessControl() }
        }
    }
    foreach ($property in $denied.PSObject.Properties) { Check $property.Value "Another ordinary user was allowed to $($property.Name.ToLowerInvariant()) the private compiler folder." }
    Check (@([IO.Directory]::GetFileSystemEntries($folder.path)).Count -eq 1 -and [IO.File]::ReadAllText($work) -eq 'fictional compiler output') 'Another ordinary user changed the private compiler folder.'

    # 4. The user removes it the way Initialize-VerifiedDeletion does.
    Invoke-As $owner {
        foreach ($file in [IO.Directory]::GetFiles($folder.path)) { [IO.File]::Delete($file) }
        [IO.Directory]::Delete($folder.path)
    }
    Check (!(Test-Path -LiteralPath $folder.path)) 'The user could not remove the private compiler folder.'

    # 5. A failure after the folder was made removes only that empty folder.
    . $named
    function Assert-InstallOwner([string]$Path) { throw 'Simulated owner check failure.' }
    $script:FolderName = [guid]::NewGuid().ToString('N')
    $made = Join-Path $systemTemp ('cage-' + $script:FolderName)
    $leftovers.Add($made)
    $result = Invoke-As $owner { Compiler-TemporaryFolder }
    Check (!$result -or $result.path -ne $made) 'A folder whose permissions could not be confirmed was still used.'
    Check (!(Test-Path -LiteralPath $made)) 'A failed private compiler folder was left behind.'

    # 6. A folder that already existed is never removed, empty or not.
    . $named
    foreach ($content in @($false, $true)) {
        $script:FolderName = [guid]::NewGuid().ToString('N')
        $existing = Join-Path $systemTemp ('cage-' + $script:FolderName)
        $leftovers.Add($existing)
        Invoke-As $owner {
            [void][IO.Directory]::CreateDirectory($existing)
            if ($content) { [IO.File]::WriteAllText((Join-Path $existing 'keep.txt'), 'fictional') }
        }
        $result = Invoke-As $owner { Compiler-TemporaryFolder }
        Check (!$result -or $result.path -ne $existing) 'A folder that already existed was used as the private compiler folder.'
        Check ([IO.Directory]::Exists($existing)) "A failure removed a folder that already existed (with content: $content)."
        if ($content) { Check (Test-Path -LiteralPath (Join-Path $existing 'keep.txt')) 'A failure removed a file from a folder that already existed.' }
    }
    . $shipped
    Write-Output "Compiler temporary folder as a standard user: $checks checks passed (logon type $script:logonType)."
} finally {
    $env:TMP, $env:TEMP = $savedTemporary
    foreach ($path in $leftovers) {
        if ([IO.Directory]::Exists($path)) {
            foreach ($file in [IO.Directory]::GetFiles($path)) { [IO.File]::Delete($file) }
            [IO.Directory]::Delete($path)
        }
    }
    foreach ($account in @($owner, $other)) { if ($account) { Remove-LocalUser -SID $account.Sid -ErrorAction SilentlyContinue } }
}
