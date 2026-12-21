# Test fixtures only. An elevated runner may assign new folders to the
# Administrators group. Model an ordinary per-user folder without changing
# the installer or normalizing any pre-existing directory.
function New-UserInstallFixture([string]$Path) {
    $dir = New-Item -ItemType Directory -Path $Path -ErrorAction Stop
    if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) { return }
    if ($dir.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unexpected fixture directory link.' }
    $me = [Security.Principal.WindowsIdentity]::GetCurrent().User
    $acl = Get-Acl -LiteralPath $dir.FullName -ErrorAction Stop
    $owner = $acl.GetOwner([Security.Principal.SecurityIdentifier]).Value
    if ($owner -eq $me.Value) { return }
    if ($owner -ne 'S-1-5-32-544') { throw 'Unexpected owner of new test directory.' }
    $acl.SetOwner($me)
    Set-Acl -LiteralPath $dir.FullName -AclObject $acl -ErrorAction Stop
    $actual = Get-Acl -LiteralPath $dir.FullName -ErrorAction Stop
    if ($actual.GetOwner([Security.Principal.SecurityIdentifier]).Value -ne $me.Value) {
        throw 'Could not prepare a per-user test directory.'
    }
}
