#Requires -Version 5.1
<#
.SYNOPSIS
Manage a persistent, outbound Windows Firewall guard for explicit physical uplinks.
.DESCRIPTION
Preview generates a rule plan natively in PowerShell without invoking external interpreters
or writing settings. Update moves an installed guard to another upstream address without a moment
in which it protects less. Install, Update, Suspend, Resume, and Remove require an elevated, local Windows
console, verify that the script directory is not writable by unprivileged shared groups, and
write a private, redacted operation log (Suspend and Remove continue even if logging fails).
Status observes managed policy. Only separate fault probes and filter events can establish
that a tested connection was blocked.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [ValidateSet('Preview', 'Install', 'Update', 'Status', 'Suspend', 'Resume', 'Remove')]
    [string]$Action,

    [string[]]$InterfaceAlias,
    [switch]$IncludeAllPhysicalAdapters,
    [switch]$AllowUncoveredPhysicalAdapters,
    [string]$UpstreamAddress,
    [int]$UpstreamPort,
    [ValidateSet('TCP', 'UDP')]
    [string]$UpstreamProtocol = 'TCP',
    [string[]]$DhcpServer,
    [switch]$RequireActiveTunnel,
    [string]$LogDirectory = $env:LOCALAPPDATA
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$Group = 'CPPEK-KillSwitch-v1'
$Owner = 'Cross-platform privacy environment kit: managed uplink guard v1'
$tunnelRegex = '(?i)^meta(?:[-_]tun)?[0-9]*$|(?:^|[\s_.-])(?:(?<!meta[-_])u?tun|wintun|tap|ppp|wg|ipsec|wireguard|tailscale|sing[-_]?box|mihomo|clash|xray|v2rayn)[0-9]*(?:$|[\s_.-])'
$NonTcpUdpProtocols = @(
    [pscustomobject]@{ Suffix = 'ExceptionProtoICMPv4'; Protocol = 'ICMPv4' }
    [pscustomobject]@{ Suffix = 'ExceptionProtoIGMP'; Protocol = '2' }
    [pscustomobject]@{ Suffix = 'ExceptionProtoIPv4Encap'; Protocol = '4' }
    [pscustomobject]@{ Suffix = 'ExceptionProtoIPv6Encap'; Protocol = '41' }
    [pscustomobject]@{ Suffix = 'ExceptionProtoGRE'; Protocol = '47' }
    [pscustomobject]@{ Suffix = 'ExceptionProtoESP'; Protocol = '50' }
    [pscustomobject]@{ Suffix = 'ExceptionProtoAH'; Protocol = '51' }
    [pscustomobject]@{ Suffix = 'ExceptionProtoSCTP'; Protocol = '132' }
)
$KnownNames = @(
    'IPv4OtherAddresses', 'IPv6', 'UpstreamOtherTransport', 'UpstreamOtherPorts',
    'ExceptionProtoICMPv4', 'ExceptionProtoIGMP', 'ExceptionProtoIPv4Encap', 'ExceptionProtoIPv6Encap',
    'ExceptionProtoGRE', 'ExceptionProtoESP', 'ExceptionProtoAH', 'ExceptionProtoSCTP',
    'DhcpTcp', 'DhcpOtherRemotePorts', 'DhcpOtherLocalPorts'
) | ForEach-Object { "$Group-$_" }

if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
    throw 'Run this script in Windows PowerShell 5.1 or newer on the target computer.'
}
try {
    [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
} catch {
    # Output may not be attached to a console.
}

function ConvertTo-IPv4UInt32 {
    param([string]$Value)
    $ip = $null
    if (
        [string]::IsNullOrWhiteSpace($Value) -or
        $Value -notmatch '\A\d{1,3}(?:\.\d{1,3}){3}\z' -or
        -not [Net.IPAddress]::TryParse($Value, [ref]$ip) -or
        $ip.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or
        $ip.ToString() -cne $Value
    ) {
        throw 'Use a literal IPv4 address.'
    }
    $bytes = $ip.GetAddressBytes()
    ([uint32]$bytes[0] -shl 24) -bor ([uint32]$bytes[1] -shl 16) -bor ([uint32]$bytes[2] -shl 8) -bor [uint32]$bytes[3]
}

function ConvertFrom-IPv4UInt32 {
    param([uint32]$Value)
    $b0 = ($Value -shr 24) -band 0xFF
    $b1 = ($Value -shr 16) -band 0xFF
    $b2 = ($Value -shr 8) -band 0xFF
    $b3 = $Value -band 0xFF
    "$b0.$b1.$b2.$b3"
}

function Test-PrivateIPv4UInt32 {
    param([uint32]$Value)
    # 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16
    (($Value -band 0xFF000000L) -eq 0x0A000000L) -or
    (($Value -band 0xFFF00000L) -eq 0xAC100000L) -or
    (($Value -band 0xFFFF0000L) -eq 0xC0A80000L)
}

function Test-AllowedUpstreamIPv4UInt32 {
    param([uint32]$Value)
    if (Test-PrivateIPv4UInt32 $Value) { return $true }
    # Reject unspecified, CGNAT, loopback, link-local, IETF protocol, TEST-NETs, benchmark, multicast, reserved/broadcast.
    if (
        (($Value -band 0xFF000000L) -eq 0x00000000L) -or # 0.0.0.0/8
        (($Value -band 0xFFC00000L) -eq 0x64400000L) -or # 100.64.0.0/10
        (($Value -band 0xFF000000L) -eq 0x7F000000L) -or # 127.0.0.0/8
        (($Value -band 0xFFFF0000L) -eq 0xA9FE0000L) -or # 169.254.0.0/16
        (($Value -band 0xFFFFFF00L) -eq 0xC0000000L) -or # 192.0.0.0/24
        (($Value -band 0xFFFFFF00L) -eq 0xC0000200L) -or # 192.0.2.0/24
        (($Value -band 0xFFFE0000L) -eq 0xC6120000L) -or # 198.18.0.0/15
        (($Value -band 0xFFFFFF00L) -eq 0xC6336400L) -or # 198.51.100.0/24
        (($Value -band 0xFFFFFF00L) -eq 0xCB007100L) -or # 203.0.113.0/24
        (($Value -band 0xF0000000L) -eq 0xE0000000L) -or # 224.0.0.0/4 multicast
        (($Value -band 0xF0000000L) -eq 0xF0000000L)     # 240.0.0.0/4 reserved & 255.255.255.255
    ) {
        return $false
    }
    $true
}

function Get-ComplementRanges {
    param([int64]$Start, [int64]$End, [int64[]]$Exclusions, [switch]$AsIPv4)
    $result = New-Object 'System.Collections.Generic.List[string]'
    $lower = $Start
    # End + 1 acts as one more excluded value, so the loop also writes the last range.
    foreach ($value in (@($Exclusions | Sort-Object -Unique) + ($End + 1))) {
        if ($lower -lt $value) {
            $low = $lower
            $high = $value - 1
            if ($AsIPv4) {
                $low = ConvertFrom-IPv4UInt32 ([uint32]$low)
                $high = ConvertFrom-IPv4UInt32 ([uint32]$high)
            }
            $result.Add($(if ($low -eq $high) { "$low" } else { "$low-$high" }))
        }
        $lower = $value + 1
    }
    @($result.ToArray())
}

function New-PlanRule {
    param(
        [string]$Suffix,
        [string[]]$Addresses,
        [string]$Protocol = 'Any',
        [string[]]$RemotePorts = @(),
        [string[]]$LocalPorts = @()
    )
    [pscustomobject][ordered]@{
        Name            = "$Group-$Suffix"
        RemoteAddresses = @($Addresses)
        Protocol        = $Protocol
        RemotePorts     = @($RemotePorts)
        LocalPorts      = @($LocalPorts)
    }
}

function Get-AdaptersWithoutIpInterface {
    # Names of the given adapters that are up but have no IP interface: a member of a NIC team or
    # of a network bridge, an adapter bound to a Hyper-V external switch, or the SR-IOV virtual
    # function behind a Hyper-V adapter (accelerated networking in a cloud virtual machine).
    # Windows Firewall cannot bind a rule to such an adapter (New-NetFirewallRule fails with
    # "The specified interface was not found on the system"), and its traffic leaves through the
    # team, bridge or virtual adapter that holds the IP addresses instead.
    # Adapters that are not up are never listed, and neither is anything when the IP interfaces
    # cannot be read: in both cases the adapter is handled as before.
    param([object[]]$Adapters)
    $known = @()
    try {
        $known = @(Get-NetIPInterface -ErrorAction Stop | ForEach-Object { [string]$_.InterfaceAlias } | Where-Object { $_ })
    } catch {
        return @()
    }
    if ($known.Count -eq 0) { return @() }
    @($Adapters | Where-Object { $null -ne $_ -and [string]$_.Status -eq 'Up' -and ([string]$_.Name) -notin $known } |
        ForEach-Object { [string]$_.Name })
}

$NoIpInterfaceHelp = 'It is up but has no IP interface (a NIC team or bridge member, an adapter bound to a Hyper-V switch, or an SR-IOV virtual function), so Windows Firewall cannot bind rules to it; its traffic leaves through the team, bridge or virtual adapter that holds the IP addresses.'

function New-RulePlan {
    $candidateAliases = @()
    if ($IncludeAllPhysicalAdapters) {
        $physicalAdapters = @(Get-NetAdapter -Physical -IncludeHidden -ErrorAction Stop)
        $skipped = @(Get-AdaptersWithoutIpInterface $physicalAdapters)
        $detected = @($physicalAdapters | ForEach-Object { [string]$_.Name } | Where-Object { $_ -notin $skipped })
        $candidateAliases += $detected
        if ($skipped.Count) {
            [Console]::Error.WriteLine("NOTE: -IncludeAllPhysicalAdapters leaves out $($skipped.Count) adapter(s): $($skipped -join ', '). Each is up but has no IP interface (a NIC team or bridge member, an adapter bound to a Hyper-V switch, or an SR-IOV virtual function), so Windows Firewall cannot bind rules to it. Its traffic leaves through the team, bridge or virtual adapter that holds the IP addresses; if that one is not a physical adapter, these rules do not cover it (see Prerequisites.ActiveVirtualNonTunnelAdapters in Status).")
            if (-not $detected.Count -and -not $InterfaceAlias) {
                throw 'No physical adapter with an IP interface was found, so there is nothing these rules can be bound to.'
            }
        }
    }
    if ($InterfaceAlias) {
        foreach ($item in $InterfaceAlias) {
            if ($candidateAliases -notcontains $item) { $candidateAliases += $item }
        }
    }
    if (-not $candidateAliases -or -not $UpstreamAddress -or $UpstreamPort -lt 1 -or $UpstreamPort -gt 65535) {
        throw 'Supply InterfaceAlias (or -IncludeAllPhysicalAdapters), a literal UpstreamAddress and UpstreamPort (1-65535).'
    }

    $seen = New-Object 'System.Collections.Generic.HashSet[string]' ([StringComparer]::OrdinalIgnoreCase)
    foreach ($alias in $candidateAliases) {
        if (
            $null -eq $alias -or $alias.Length -lt 1 -or $alias.Length -gt 128 -or
            $alias -cne $alias.Trim() -or $alias.StartsWith('-') -or
            $alias.Equals('any', [StringComparison]::OrdinalIgnoreCase) -or
            $alias -match '[\x00-\x1F\x7F*?\[\]`"\\]'
        ) {
            throw 'Use literal interface aliases without wildcards or control characters.'
        }
        if (-not $seen.Add($alias)) {
            throw 'Interface aliases must be unique.'
        }
    }
    $sortedAliases = @($candidateAliases | Sort-Object { $_.ToLowerInvariant() })

    $upstreamInt = ConvertTo-IPv4UInt32 $UpstreamAddress
    if (-not (Test-AllowedUpstreamIPv4UInt32 $upstreamInt)) {
        throw 'Use a public or RFC 1918 unicast IPv4 address for the upstream.'
    }
    $upstreamProto = $UpstreamProtocol.ToUpperInvariant()
    if ($upstreamProto -cnotin @('TCP', 'UDP')) {
        throw 'Use TCP or UDP for the upstream protocol.'
    }

    $dhcpInts = @()
    if ($DhcpServer) {
        foreach ($server in $DhcpServer) {
            $srvInt = ConvertTo-IPv4UInt32 $server
            if (-not (Test-PrivateIPv4UInt32 $srvInt)) {
                throw 'DHCP servers must be literal RFC 1918 IPv4 addresses.'
            }
            if ($srvInt -eq $upstreamInt) {
                throw 'The upstream and a DHCP server cannot share an address.'
            }
            $dhcpInts += [int64]$srvInt
        }
        $dhcpInts = @($dhcpInts | Sort-Object -Unique)
    }

    $dhcpAddressInts = @(if ($dhcpInts.Count) { $dhcpInts + [int64]0xFFFFFFFFL })
    $exceptionInts = @((@([int64]$upstreamInt) + $dhcpAddressInts) | Sort-Object -Unique)
    $ipv4Other = Get-ComplementRanges -Start 0 -End 4294967295L -Exclusions $exceptionInts -AsIPv4
    $upstreamStr = ConvertFrom-IPv4UInt32 $upstreamInt
    $exceptionAddressStrings = @($exceptionInts | ForEach-Object { ConvertFrom-IPv4UInt32 ([uint32]$_) })
    $otherTransport = if ($upstreamProto -ceq 'TCP') { 'UDP' } else { 'TCP' }
    $otherPorts = Get-ComplementRanges -Start 0 -End 65535 -Exclusions @([int64]$UpstreamPort)

    $rules = New-Object 'System.Collections.Generic.List[object]'
    $rules.Add((New-PlanRule -Suffix 'IPv4OtherAddresses' -Addresses $ipv4Other))
    $rules.Add((New-PlanRule -Suffix 'IPv6' -Addresses @('::/1', '8000::/1')))
    $rules.Add((New-PlanRule -Suffix 'UpstreamOtherTransport' -Addresses @($upstreamStr) -Protocol $otherTransport))
    $rules.Add((New-PlanRule -Suffix 'UpstreamOtherPorts' -Addresses @($upstreamStr) -Protocol $upstreamProto -RemotePorts $otherPorts))
    foreach ($protoEntry in $NonTcpUdpProtocols) {
        $rules.Add((New-PlanRule -Suffix $protoEntry.Suffix -Addresses $exceptionAddressStrings -Protocol $protoEntry.Protocol))
    }
    if ($dhcpAddressInts.Count) {
        $dhcpStrings = @($dhcpAddressInts | ForEach-Object { ConvertFrom-IPv4UInt32 ([uint32]$_) })
        $rules.Add((New-PlanRule -Suffix 'DhcpTcp' -Addresses $dhcpStrings -Protocol 'TCP'))
        $rules.Add((New-PlanRule -Suffix 'DhcpOtherRemotePorts' -Addresses $dhcpStrings -Protocol 'UDP' -RemotePorts (Get-ComplementRanges -Start 0 -End 65535 -Exclusions @(67))))
        $rules.Add((New-PlanRule -Suffix 'DhcpOtherLocalPorts' -Addresses $dhcpStrings -Protocol 'UDP' -RemotePorts @('67') -LocalPorts (Get-ComplementRanges -Start 0 -End 65535 -Exclusions @(68))))
    }

    [pscustomobject][ordered]@{
        SchemaVersion    = 2
        InterfaceAliases = $sortedAliases
        UpstreamAddress  = $upstreamStr
        UpstreamPort     = $UpstreamPort
        UpstreamProtocol = $upstreamProto
        DhcpServers      = @($dhcpInts | ForEach-Object { ConvertFrom-IPv4UInt32 ([uint32]$_) })
        Rules            = @($rules.ToArray())
    }
}

function New-PlanFor {
    # New-RulePlan reads the script parameters. Hide them behind explicit values for this one call.
    param([string[]]$InterfaceAlias, [string]$UpstreamAddress, [int]$UpstreamPort, [string]$UpstreamProtocol, [string[]]$DhcpServer)
    $IncludeAllPhysicalAdapters = $false
    New-RulePlan
}

function Get-InstalledPlan {
    # Work out the plan behind the installed rules. Test-RulesMatch then decides whether every rule
    # really is as that plan says, so a damaged or edited set is never taken as a starting point.
    param([object[]]$Rules)
    $byName = @{}
    foreach ($rule in $Rules) { $byName[[string]$rule.Name] = $rule }
    foreach ($suffix in 'IPv4OtherAddresses', 'UpstreamOtherTransport', 'UpstreamOtherPorts') {
        if (-not $byName.ContainsKey("$Group-$suffix")) { return $null }
    }
    $aliases = @(($byName["$Group-IPv4OtherAddresses"] | Get-NetFirewallInterfaceFilter -ErrorAction Stop).InterfaceAlias)
    $address = @(($byName["$Group-UpstreamOtherTransport"] | Get-NetFirewallAddressFilter -ErrorAction Stop).RemoteAddress)
    $ports = $byName["$Group-UpstreamOtherPorts"] | Get-NetFirewallPortFilter -ErrorAction Stop
    # The one port missing from the blocked ranges is the upstream port.
    $next = 0
    $open = @(foreach ($range in @($ports.RemotePort | ForEach-Object {
        $ends = @(([string]$_) -split '-')
        [pscustomobject]@{ Low = [int]$ends[0]; High = [int]$ends[-1] }
    } | Sort-Object Low)) {
        for (; $next -lt $range.Low; $next++) { $next }
        $next = $range.High + 1
    }) + @(for (; $next -le 65535; $next++) { $next })
    if ($address.Count -ne 1 -or $open.Count -ne 1) { return $null }
    New-PlanFor -InterfaceAlias $aliases -UpstreamAddress (Normalize-RemoteAddress $address[0]) -UpstreamPort $open[0] `
        -UpstreamProtocol (Normalize-Protocol ([string]$ports.Protocol)) -DhcpServer (Get-InstalledDhcp $Rules)
}

function Get-InstalledDhcp {
    param([object[]]$Rules)
    @($Rules | Where-Object { $_.Name -ceq "$Group-DhcpTcp" } | ForEach-Object {
        ($_ | Get-NetFirewallAddressFilter -ErrorAction Stop).RemoteAddress
    } | ForEach-Object { Normalize-RemoteAddress $_ } | Where-Object { $_ -ne '255.255.255.255' })
}

function Get-UnfinishedPlan {
    # The plan that ends an upstream change which was stopped halfway. The rules that change does
    # not touch must still be as planned. Switch-RulePlan sets all others and checks the whole set.
    param([object[]]$Rules, [bool]$Enabled)
    $last = @($Rules | Where-Object { $_.Name -ceq "$Group-IPv4OtherAddresses" })
    if ($last.Count -ne 1) { return $null }
    $plan = New-PlanFor -InterfaceAlias @(($last[0] | Get-NetFirewallInterfaceFilter -ErrorAction Stop).InterfaceAlias) `
        -UpstreamAddress $UpstreamAddress -UpstreamPort $UpstreamPort -UpstreamProtocol $UpstreamProtocol -DhcpServer (Get-InstalledDhcp $Rules)
    $fixed = $plan.PSObject.Copy()
    $fixed.Rules = @($plan.Rules | Where-Object { $_.Name -like '*-Dhcp*' -or $_.Name -ceq "$Group-IPv6" })
    $kept = @($Rules | Where-Object { $_.Name -cin $fixed.Rules.Name })
    if (@($Rules).Count -eq @($plan.Rules).Count -and (Test-RulesMatch $kept $fixed $Enabled)) { $plan }
}

function Get-ClosedPlan {
    # The same plan without its upstream exception: only the DHCP addresses stay out of the block.
    param($Plan)
    $keep = @(if ($Plan.DhcpServers.Count) {
        @($Plan.DhcpServers) + '255.255.255.255' | ForEach-Object { [int64](ConvertTo-IPv4UInt32 $_) }
    })
    $closed = $Plan.PSObject.Copy()
    $closed.Rules = @($Plan.Rules | ForEach-Object {
        $rule = $_.PSObject.Copy()
        if ($rule.Name -ceq "$Group-IPv4OtherAddresses") {
            # In two halves: Windows may read the whole range back in another form, like Any.
            $rule.RemoteAddresses = @(foreach ($half in @(0L, 2147483647L), @(2147483648L, 4294967295L)) {
                Get-ComplementRanges -Start $half[0] -End $half[1] -Exclusions @($keep | Where-Object { $_ -ge $half[0] -and $_ -le $half[1] }) -AsIPv4
            })
        }
        $rule
    })
    $closed
}

function Set-PlanRule {
    param($Entry)
    $params = @{ PolicyStore = 'PersistentStore'; Name = $Entry.Name; RemoteAddress = [string[]]$Entry.RemoteAddresses }
    if ($Entry.Protocol -in @('TCP', 'UDP')) {
        $params.Protocol = $Entry.Protocol
        $params.RemotePort = [string[]]$(if (@($Entry.RemotePorts).Count) { $Entry.RemotePorts } else { 'Any' })
    }
    Set-NetFirewallRule @params -ErrorAction Stop
}

function Switch-RulePlan {
    # Close the upstream exception first, change the other rules while nothing gets out, and open
    # the new exception last. Stopping anywhere in between leaves the network blocked, never open.
    param($Plan, [bool]$Enabled)
    $closed = Get-ClosedPlan $Plan
    $last = "$Group-IPv4OtherAddresses"
    Set-PlanRule (@($closed.Rules | Where-Object { $_.Name -ceq $last })[0])
    foreach ($entry in @($Plan.Rules | Where-Object { $_.Name -cne $last -and $_.Name -notlike '*-Dhcp*' -and $_.Name -cne "$Group-IPv6" })) {
        Set-PlanRule $entry
    }
    if (-not (Test-RulesMatch @(Get-PolicySet 'PersistentStore') $closed $Enabled)) {
        throw 'The changed firewall filters differ from the plan.'
    }
    Set-PlanRule (@($Plan.Rules | Where-Object { $_.Name -ceq $last })[0])
    if (-not (Test-RulesMatch @(Get-PolicySet 'PersistentStore') $Plan $Enabled) -or
        ($Enabled -and -not (Test-RulesMatch @(Get-PolicySet 'ActiveStore') $Plan $true))) {
        throw 'The effective firewall filters differ from the plan.'
    }
}

function Get-DhcpEnabledAliases {
    param([string[]]$Aliases)
    @(foreach ($alias in $Aliases) {
        $ipInterface = @(Get-NetIPInterface -InterfaceAlias $alias -AddressFamily IPv4 -ErrorAction SilentlyContinue)
        if (@($ipInterface | Where-Object { [string]$_.Dhcp -eq 'Enabled' }).Count) { $alias }
    })
}

$DhcpGuidance = 'Find the DHCP server with: Get-CimInstance Win32_NetworkAdapterConfiguration | Where-Object DHCPEnabled | Select-Object Description, DHCPServer (or "ipconfig /all"), then pass it with -DhcpServer.'

function Assert-UnlinkedLocalDirectory {
    param([string]$Path, [string]$Label)
    if ([string]::IsNullOrWhiteSpace($Path) -or $Path -notmatch '^[A-Za-z]:[\\/]') {
        throw "$Label must be an existing, absolute local Windows directory."
    }
    $full = [IO.Path]::GetFullPath($Path)
    $drive = [IO.DriveInfo]::new([IO.Path]::GetPathRoot($full))
    if ([string]$drive.DriveType -notin @('Fixed', 'Removable', 'Ram')) {
        throw "$Label must be on a local drive."
    }
    $ancestors = @()
    for ($dir = [IO.DirectoryInfo]::new($full); $null -ne $dir; $dir = $dir.Parent) {
        $ancestors = @($dir) + $ancestors
    }
    foreach ($dir in $ancestors) {
        $attr = [IO.File]::GetAttributes($dir.FullName)
        if (($attr -band [IO.FileAttributes]::ReparsePoint) -or -not ($attr -band [IO.FileAttributes]::Directory)) {
            throw "$Label must be a real directory without redirected parents."
        }
    }
    $full
}

function Get-SharedWriteGrant {
    # Which allow entries let a shared, unprivileged group change a file, or add, rename or delete
    # files in a directory? Read and execute rights pass (for example the Users entry on
    # C:\Program Files). Request rules in SID form to avoid localized account names.
    param([object[]]$Rule)
    $groupNames = @{
        'S-1-1-0'      = 'Everyone'
        'S-1-5-4'      = 'INTERACTIVE'
        'S-1-5-11'     = 'Authenticated Users'
        'S-1-5-32-545' = 'Users'
        'S-1-5-32-546' = 'Guests'
    }
    # WriteData, AppendData, WriteExtendedAttributes, DeleteSubdirectoriesAndFiles, WriteAttributes,
    # Delete, ChangePermissions and TakeOwnership (0x000D0156 = 852310), plus GENERIC_ALL and
    # GENERIC_WRITE. Write, Modify and FullControl all contain one of these bits.
    $changeRights = [long]0x000D0156 -bor [long]0x10000000 -bor [long]0x40000000
    @(foreach ($entry in @($Rule)) {
        if ($null -eq $entry) { continue }
        if ([string]$entry.AccessControlType -ne 'Allow') { continue }
        # Inherit-only entries apply to items created later inside a directory, not to the item itself.
        if (([int]$entry.PropagationFlags -band 2) -ne 0) { continue }
        $sid = [string]$entry.IdentityReference
        if (-not $groupNames.ContainsKey($sid)) { continue }
        $rights = ([long]$entry.FileSystemRights) -band 0xFFFFFFFFL
        if (($rights -band $changeRights) -ne 0) {
            [pscustomobject]@{ Group = $groupNames[$sid]; Sid = $sid; Rights = [string]$entry.FileSystemRights }
        }
    })
}

function Assert-SafeElevatedScriptPath {
    # Install and Resume refuse to run elevated from a folder that other local users could change,
    # or that is redirected (a OneDrive folder, a junction). Remove and Suspend only warn and carry
    # on: they only switch off or delete rules this kit created, and if the script had been altered
    # this check would be gone too, so refusing them would protect nothing and only keep the network
    # blocked (for example with the kit unpacked to a new folder under C:\ or on a OneDrive desktop).
    param([switch]$WarnOnly)
    if (-not $PSCommandPath) { return }
    $problem = $null
    try {
        $scriptDir = Assert-UnlinkedLocalDirectory -Path (Split-Path -Parent $PSCommandPath) -Label 'Script directory'
        $attr = [IO.File]::GetAttributes($PSCommandPath)
        if (($attr -band [IO.FileAttributes]::ReparsePoint) -or ($attr -band [IO.FileAttributes]::Directory)) {
            throw 'Manage-WindowsKillSwitch.ps1 must be a regular local file without links.'
        }
        $drive = [IO.DriveInfo]::new([IO.Path]::GetPathRoot($scriptDir))
        if ($drive.DriveFormat -in @('NTFS', 'ReFS')) {
            # Reject script execution as Administrator from directories writable by shared unprivileged SIDs.
            foreach ($itemPath in @($scriptDir, $PSCommandPath)) {
                $acl = Get-Acl -LiteralPath $itemPath -ErrorAction Stop
                $entries = $acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier])
                foreach ($grant in @(Get-SharedWriteGrant -Rule $entries)) {
                    throw "$($grant.Group) can change '$itemPath'. Move the kit to a folder only administrators and your own account can change before running elevated."
                }
            }
        }
    } catch {
        $problem = $_.Exception.Message
    }
    if ($null -eq $problem) { return }
    if ($WarnOnly) {
        [Console]::Error.WriteLine("WARNING: $problem")
        [Console]::Error.WriteLine("WARNING: $Action continues anyway, because it only switches off or deletes rules this kit created. Move the kit to a private folder before the next Install or Resume.")
        return
    }
    $undo = "To switch the rules off without this script, run in an elevated PowerShell: Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object { `$_.Group -ceq '$Group' -and `$_.Description -ceq '$Owner' } | ForEach-Object { Disable-NetFirewallRule -PolicyStore PersistentStore -Name `$_.Name } (or use -Action Suspend or -Action Remove, which only warn about the folder). See the manual undo section of WINDOWS-KILL-SWITCH.md."
    throw "$problem $undo"
}

function Set-PrivateFileAcl {
    param([string]$FilePath, [Security.Principal.SecurityIdentifier]$OperatorSid)
    $drive = [IO.DriveInfo]::new([IO.Path]::GetPathRoot($FilePath))
    if ($drive.DriveFormat -notin @('NTFS', 'ReFS')) { return }
    $acl = New-Object Security.AccessControl.FileSecurity
    $acl.SetAccessRuleProtection($true, $false)
    foreach ($sidValue in @('S-1-5-18', 'S-1-5-32-544', $OperatorSid.Value)) {
        $sid = New-Object Security.Principal.SecurityIdentifier($sidValue)
        $rule = New-Object Security.AccessControl.FileSystemAccessRule(
            $sid, [Security.AccessControl.FileSystemRights]::FullControl, [Security.AccessControl.AccessControlType]::Allow
        )
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $FilePath -AclObject $acl -ErrorAction Stop
}

function Get-RedactedPlanSummary {
    param($Plan)
    [pscustomobject][ordered]@{
        SchemaVersion    = $Plan.SchemaVersion
        InterfaceCount   = @($Plan.InterfaceAliases).Count
        UpstreamAddress  = '[redacted]'
        UpstreamPort     = $Plan.UpstreamPort
        UpstreamProtocol = $Plan.UpstreamProtocol
        DhcpServerCount  = @($Plan.DhcpServers).Count
        RuleCount        = @($Plan.Rules).Count
        RuleNames        = @($Plan.Rules | ForEach-Object { $_.Name })
    }
}

function Get-PolicySet {
    param([string]$Store)
    @(Get-NetFirewallRule -PolicyStore $Store -ErrorAction Stop | Where-Object {
        $_.Name -in $KnownNames -or $_.Name -like "$Group-*" -or $_.Group -eq $Group
    })
}

function Test-OwnedRule {
    param($Rule)
    $Rule.Name -cin $KnownNames -and $Rule.Group -ceq $Group -and $Rule.Description -ceq $Owner
}

function Test-SameSet {
    param($Left, $Right)
    $l = @($Left | ForEach-Object { ([string]$_).Trim().ToLowerInvariant() } | Where-Object { $_ } | Sort-Object -Unique)
    $r = @($Right | ForEach-Object { ([string]$_).Trim().ToLowerInvariant() } | Where-Object { $_ } | Sort-Object -Unique)
    if ($l.Count -ne $r.Count) { return $false }
    for ($i = 0; $i -lt $l.Count; $i++) {
        if ($l[$i] -cne $r[$i]) { return $false }
    }
    $true
}

function Normalize-RemoteAddress {
    param([string]$Value)
    switch -Regex ($Value.Trim().ToLowerInvariant()) {
        '^(.+)/(32|255\.255\.255\.255)$' { return $Matches[1] }
        '^(::|0:0:0:0:0:0:0:0)-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff$' { return '::/0' }
        '^(0:0:0:0:0:0:0:0)/0$' { return '::/0' }
        '^(::|0:0:0:0:0:0:0:0)-7fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff$' { return '::/1' }
        '^(0:0:0:0:0:0:0:0)/1$' { return '::/1' }
        '^8000:(0:0:0:0:0:0:0|:)-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff$' { return '8000::/1' }
        '^8000(:0){7}/1$' { return '8000::/1' }
        default { return $Value.Trim().ToLowerInvariant() }
    }
}

function Normalize-Protocol {
    param([string]$Value)
    switch ($Value.Trim().ToUpperInvariant()) {
        '1' { 'ICMPv4' }
        'ICMPV4' { 'ICMPv4' }
        '6' { 'TCP' }
        'TCP' { 'TCP' }
        '17' { 'UDP' }
        'UDP' { 'UDP' }
        '256' { 'Any' }
        'ANY' { 'Any' }
        default { $Value.Trim() }
    }
}

function Test-Any {
    param($Value)
    @($Value | Where-Object { $_ -and [string]$_ -ne 'Any' }).Count -eq 0
}

function Test-RulesMatch {
    param($Actual, $Plan, [bool]$Enabled)
    if (@($Actual).Count -ne @($Plan.Rules).Count) { return $false }
    foreach ($entry in $Plan.Rules) {
        $matched = @($Actual | Where-Object { $_.Name -ceq $entry.Name })
        if ($matched.Count -ne 1) { return $false }
        $rule = $matched[0]
        if (-not (Test-OwnedRule $rule) -or [string]$rule.Direction -ne 'Outbound' -or
            [string]$rule.Action -ne 'Block' -or [string]$rule.Profile -ne 'Any' -or
            (([string]$rule.Enabled -eq 'True') -ne $Enabled)) {
            return $false
        }

        $addresses = $rule | Get-NetFirewallAddressFilter -ErrorAction Stop
        $ports = $rule | Get-NetFirewallPortFilter -ErrorAction Stop
        $interfaces = $rule | Get-NetFirewallInterfaceFilter -ErrorAction Stop
        $types = $rule | Get-NetFirewallInterfaceTypeFilter -ErrorAction Stop
        $application = $rule | Get-NetFirewallApplicationFilter -ErrorAction Stop
        $service = $rule | Get-NetFirewallServiceFilter -ErrorAction Stop
        $security = @($rule | Get-NetFirewallSecurityFilter -ErrorAction Stop)
        if ($security.Count -ne 1) { return $false }
        $security = $security[0]
        if (-not (Test-Any $rule.Owner) -or
            -not (Test-Any $security.LocalUser) -or -not (Test-Any $security.RemoteUser) -or
            -not (Test-Any $security.RemoteMachine) -or [string]$security.Authentication -ne 'NotRequired' -or
            [string]$security.Encryption -ne 'NotRequired' -or [string]$security.OverrideBlockRules -ne 'False') {
            return $false
        }
        $protocol = Normalize-Protocol ([string]$ports.Protocol)
        $local = if (@($entry.LocalPorts).Count) { $entry.LocalPorts } else { 'Any' }
        $remote = if (@($entry.RemotePorts).Count) { $entry.RemotePorts } else { 'Any' }
        $actualAddresses = @($addresses.RemoteAddress | ForEach-Object { Normalize-RemoteAddress $_ })
        if ($protocol -cne $entry.Protocol -or
            -not (Test-SameSet $ports.LocalPort $local) -or
            -not (Test-SameSet $ports.RemotePort $remote) -or
            -not (Test-SameSet $actualAddresses $entry.RemoteAddresses) -or
            -not (Test-SameSet $interfaces.InterfaceAlias $Plan.InterfaceAliases) -or
            -not (Test-Any $addresses.LocalAddress) -or -not (Test-Any $types.InterfaceType) -or
            -not (Test-Any $application.Program) -or -not (Test-Any $service.Service)) {
            return $false
        }
        $package = $application.PSObject.Properties['Package']
        if ($null -ne $package -and -not (Test-Any $package.Value)) { return $false }
    }
    $true
}

function Get-GuardPrerequisites {
    param($Plan)
    $windowsServices = @(Get-Service -Name BFE, MpsSvc -ErrorAction Stop)
    if ($windowsServices.Count -ne 2 -or @($windowsServices | Where-Object { $_.Status -ne 'Running' }).Count) {
        throw 'The Base Filtering Engine and Windows Firewall services must be running.'
    }
    $profiles = @(Get-NetFirewallProfile -PolicyStore ActiveStore -ErrorAction Stop)
    if (-not (Test-SameSet @($profiles.Name) @('Domain', 'Private', 'Public'))) {
        throw 'Could not verify the three effective firewall profiles.'
    }
    foreach ($firewallProfile in $profiles) {
        if ([string]$firewallProfile.Enabled -ne 'True' -or [string]$firewallProfile.AllowLocalFirewallRules -eq 'False') {
            throw 'All profiles must have Windows Firewall and local rule merging enabled.'
        }
        foreach ($disabled in @($firewallProfile.DisabledInterfaceAliases | Where-Object { $_ -and $_ -ne 'NotConfigured' })) {
            foreach ($alias in $Plan.InterfaceAliases) {
                if ($disabled -eq 'Any' -or $alias -like $disabled) {
                    throw 'A profile excludes at least one selected adapter from Windows Firewall.'
                }
            }
        }
    }
    $allAdapters = @(Get-NetAdapter -IncludeHidden -ErrorAction Stop)
    $physical = @($allAdapters | Where-Object { $_.HardwareInterface -eq $true })
    foreach ($alias in $Plan.InterfaceAliases) {
        if (@($physical | Where-Object { $_.Name -eq $alias }).Count -ne 1) {
            throw "The selected physical adapter could not be identified: $alias"
        }
    }
    $withoutIpInterface = @(Get-AdaptersWithoutIpInterface $physical)
    foreach ($alias in $Plan.InterfaceAliases) {
        if ($alias -in $withoutIpInterface) {
            throw "The selected adapter cannot be used: $alias. $NoIpInterfaceHelp Leave it out of -InterfaceAlias (-IncludeAllPhysicalAdapters skips it)."
        }
    }
    $otherActivePhysical = @($physical | Where-Object {
        $_.Status -eq 'Up' -and $_.Name -notin $Plan.InterfaceAliases -and $_.Name -notin $withoutIpInterface
    } | ForEach-Object { $_.Name })

    $virtualBridges = @($allAdapters | Where-Object {
        $_.HardwareInterface -ne $true -and $_.Status -eq 'Up' -and
        $_.Name -notin $Plan.InterfaceAliases -and
        ($_.Name -notmatch $tunnelRegex -and $_.InterfaceDescription -notmatch $tunnelRegex)
    } | ForEach-Object { $_.Name })

    [pscustomobject]@{
        Profiles = @($profiles.Name)
        PhysicalAdapters = @($physical | Where-Object { $_.Name -in $Plan.InterfaceAliases } |
            Select-Object Name, InterfaceIndex, Status)
        OtherActivePhysicalAdapters = $otherActivePhysical
        ActiveVirtualNonTunnelAdapters = $virtualBridges
        AllActivePhysicalCovered = ($otherActivePhysical.Count -eq 0)
        PhysicalAdaptersWithoutIpInterface = $withoutIpInterface
    }
}

function Test-ActiveTunnelRoutePresent {
    try {
        $tunnelIndexes = @(
            Get-NetAdapter -IncludeHidden -ErrorAction Stop | Where-Object {
                $_.HardwareInterface -eq $false -and $_.Status -eq 'Up' -and
                ($_.Name -match $tunnelRegex -or $_.InterfaceDescription -match $tunnelRegex)
            } | ForEach-Object {
                $ifIdxProp = $_.PSObject.Properties['InterfaceIndex']
                if ($null -eq $ifIdxProp) { $ifIdxProp = $_.PSObject.Properties['ifIndex'] }
                if ($null -ne $ifIdxProp) { [int]$ifIdxProp.Value }
            }
        )
        if ($tunnelIndexes.Count -eq 0) { return $false }
        $prefixes = @('0.0.0.0/0', '0.0.0.0/1', '128.0.0.0/1', '::/0', '::/1', '8000::/1', '2000::/3')
        $routes = @(
            Get-NetRoute -PolicyStore ActiveStore -ErrorAction Stop | Where-Object {
                [string]$_.State -ne 'Dead' -and
                $_.DestinationPrefix -in $prefixes -and
                ([int]$_.InterfaceIndex) -in $tunnelIndexes
            }
        )
        # Never combine split defaults from different tunnels or address families.
        foreach ($index in $tunnelIndexes) {
            $onInterface = @($routes | Where-Object { [int]$_.InterfaceIndex -eq $index } |
                ForEach-Object { [string]$_.DestinationPrefix })
            if ('0.0.0.0/0' -in $onInterface -or '::/0' -in $onInterface -or '2000::/3' -in $onInterface -or
                ('0.0.0.0/1' -in $onInterface -and '128.0.0.0/1' -in $onInterface) -or
                ('::/1' -in $onInterface -and '8000::/1' -in $onInterface)) {
                return $true
            }
        }
        return $false
    } catch {
        return $false
    }
}

function Write-GuardLog {
    param([string]$Event, $Data)
    if ($null -eq $logWriter -or $null -eq $logPath) { return }
    try {
        $logWriter.WriteLine(([ordered]@{ Utc = [DateTime]::UtcNow.ToString('o'); Event = $Event; Action = $Action; Data = $Data } |
            ConvertTo-Json -Depth 8 -Compress))
    } catch {
        if ($Action -notin @('Remove', 'Suspend', 'Update')) { throw }
        $script:logPath = $null
        [Console]::Error.WriteLine("WARNING: $Action continues with an incomplete log: $($_.Exception.Message)")
    }
}

function Clear-WatcherSuspensionRecord {
    # Watch-WindowsTunnelGuard.ps1 leaves CPPEK-TunnelGuard-KillSwitchSuspended.json in its
    # -LogDirectory while it holds the kill switch suspended, and a later watcher run re-arms (or
    # takes over) a suspension whose record it finds stale. A deliberate Suspend or Resume here
    # supersedes that record, so it is deleted from this script's -LogDirectory (the same default,
    # %LOCALAPPDATA%); otherwise a later watcher run could undo this manual Suspend. File.Delete
    # removes a link in its place, not the link's target. Failure only prints a warning.
    try {
        if ([string]::IsNullOrWhiteSpace($LogDirectory)) { return }
        $recordPath = Join-Path $LogDirectory 'CPPEK-TunnelGuard-KillSwitchSuspended.json'
        if ([IO.File]::Exists($recordPath)) {
            [IO.File]::Delete($recordPath)
            Write-GuardLog 'watcher-suspension-record-cleared' @{}
            [Console]::Error.WriteLine("Removed the Watch-WindowsTunnelGuard suspension record, so a later watcher run without -ManageKillSwitch will not undo this $Action.")
        }
    } catch {
        [Console]::Error.WriteLine("WARNING: Could not remove the Watch-WindowsTunnelGuard suspension record ($($_.Exception.Message)). A later SyncOnce or Watch run may re-arm or take over the kill switch.")
    }
}

function Set-ReleaseMark {
    # Tell a running Watch-WindowsTunnelGuard.ps1 that these rules were switched off by hand, or that
    # this is over. The event exists only while a watcher runs; without one there is nothing to tell.
    param([bool]$Released)
    $mark = $null
    try {
        if ([Threading.EventWaitHandle]::TryOpenExisting("Global\$Group-Released", [ref]$mark)) {
            if ($Released) { [void]$mark.Set() } else { [void]$mark.Reset() }
        }
    } catch {
        [Console]::Error.WriteLine("WARNING: Could not tell the running watcher about this $Action ($($_.Exception.Message)). Close the watcher window if the rules do not stay as you set them.")
    } finally {
        if ($null -ne $mark) { $mark.Dispose() }
    }
}

function Close-GuardLog {
    param($Stream)
    if ($null -eq $Stream) { return }
    try {
        $Stream.Dispose()
    } catch {
        if ($Action -notin @('Remove', 'Suspend')) { throw }
        [Console]::Error.WriteLine("WARNING: Could not close the $Action log: $($_.Exception.Message)")
    }
}

function Remove-OwnedRules {
    param([string[]]$Names)
    $removed = @()
    foreach ($rule in @(Get-PolicySet 'PersistentStore')) {
        if ($rule.Name -cin $Names -and (Test-OwnedRule $rule)) {
            Remove-NetFirewallRule -PolicyStore PersistentStore -Name $rule.Name -ErrorAction Stop
            $removed += $rule.Name
        }
    }
    $removed
}

# Protection state. This part is the same in Manage-WindowsKillSwitch.ps1,
# Manage-WindowsLanDnsGuard.ps1 and Watch-WindowsTunnelGuard.ps1, so all three give one answer.
# Chinese words are spelled as code points because the scripts are plain ASCII.
$ProtectionWords = @{
    'not-installed' = -join [char[]](0x672A, 0x5B89, 0x88C5)
    'suspended'     = -join [char[]](0x5DF2, 0x6682, 0x505C)
    'partial'       = -join [char[]](0x672A, 0x5B8C, 0x5168, 0x4FDD, 0x62A4)
    'armed'         = -join [char[]](0x5DF2, 0x542F, 0x7528)
    'unverified'    = -join [char[]](0x5F85, 0x6838, 0x5B9E)
}

function Get-MissingRuleNames {
    # Names of a full set that have no rule. The kill switch has its three DHCP rules only when it
    # was installed with -DhcpServer. When all three are absent, one of the protocol rules tells
    # whether they belong: it then lists the DHCP addresses as well as the upstream address.
    param([object[]]$Rules, [string[]]$Names)
    $present = @($Rules | ForEach-Object { [string]$_.Name })
    $missing = @($Names | Where-Object { $_ -cnotin $present })
    $dhcp = @($Names | Where-Object { $_ -like '*-Dhcp*' })
    if ($dhcp.Count -and @($dhcp | Where-Object { $_ -in $missing }).Count -eq $dhcp.Count) {
        $addresses = @()
        foreach ($rule in @($Rules | Where-Object { $_.Name -like '*-ExceptionProto*' } | Select-Object -First 1)) {
            $addresses = @(($rule | Get-NetFirewallAddressFilter -ErrorAction Stop).RemoteAddress)
        }
        if ($addresses.Count -le 1) { $missing = @($missing | Where-Object { $_ -notin $dhcp }) }
    }
    # Manage-WindowsKillSwitch.ps1 -Action Update first blocks the upstream too and opens the new one
    # last. Stopped in between, every rule exists but the set would block the upstream itself.
    $node, $rest = foreach ($suffix in 'UpstreamOtherTransport', 'IPv4OtherAddresses') {
        $rule = @($Rules | Where-Object { $_.Name -clike "*-$suffix" })
        , @(if ($rule.Count -eq 1) { ($rule[0] | Get-NetFirewallAddressFilter -ErrorAction Stop).RemoteAddress })
    }
    $address = (([string]$node) -split '/')[0] -as [version]
    if ($address -and @($rest | Where-Object {
        $ends = @(([string]$_) -replace '/(32|255\.255\.255\.255)$' -split '-')  # One address has equal ends.
        $_ -in 'Any', '0.0.0.0/0' -or (($ends[0] -as [version]) -and [version]$ends[0] -le $address -and $address -le [version]$ends[-1])
    }).Count) { $missing = @($missing) + 'CPPEK-KillSwitch-v1-UnfinishedUpdate' }
    $missing
}

function Get-UncoveredAdapters {
    # Physical adapters in use that at least one of the rules is not bound to, for example a network
    # card or USB adapter that was added after Install.
    param([object[]]$Rules)
    $physical = @(Get-NetAdapter -IncludeHidden -ErrorAction Stop | Where-Object { $_.HardwareInterface -eq $true })
    $without = @(Get-AdaptersWithoutIpInterface $physical)
    $inUse = @($physical | Where-Object { [string]$_.Status -eq 'Up' -and [string]$_.Name -notin $without } |
        ForEach-Object { [string]$_.Name })
    if ($inUse.Count -eq 0) { return @() }
    $uncovered = @(foreach ($rule in $Rules) {
        $bound = @(($rule | Get-NetFirewallInterfaceFilter -ErrorAction Stop).InterfaceAlias | ForEach-Object { [string]$_ })
        if ('Any' -notin $bound) { $inUse | Where-Object { $_ -notin $bound } }
    })
    @($uncovered | Sort-Object -Unique)
}

function Get-GuardProtection {
    # armed means: every rule of the set exists, is switched on and is bound to every physical
    # adapter in use. Anything less while rules are on is partial, never armed.
    param([object[]]$Rules, [string[]]$Names)
    $all = @($Rules | Where-Object { $null -ne $_ })
    $enabledCount = @($all | Where-Object { [string]$_.Enabled -eq 'True' }).Count
    $missing = @()
    $uncovered = @()
    $state = 'not-installed'
    if ($all.Count) {
        $state = if ($enabledCount -eq 0) { 'suspended' } elseif ($enabledCount -eq $all.Count) { 'unverified' } else { 'partial' }
        try {
            $missing = @(Get-MissingRuleNames $all $Names)
            if ($enabledCount) { $uncovered = @(Get-UncoveredAdapters $all) }
            if ($state -eq 'unverified') {
                $state = if ($missing.Count -or $uncovered.Count) { 'partial' } else { 'armed' }
            }
        } catch {
            # The rules were read but not their details or the adapters. Do not claim protection.
            if ($missing.Count -and $enabledCount) { $state = 'partial' }
        }
    }
    [pscustomobject]@{ State = $state; Text = $ProtectionWords[$state]; MissingRules = $missing; UncoveredAdapters = $uncovered }
}
# End of the shared protection state.

# Uninstall helpers. This part is the same in both Manage-*.ps1 scripts.
function Stop-KitWatcher {
    # Before the last rules go, ask a running Watch-WindowsTunnelGuard.ps1 to finish. It is asked
    # through a named event that only this kit's watcher creates and waits for: no process is looked
    # up or ended. While the kit's other rule group is installed the watcher is still needed.
    # A problem here never stops Remove.
    param([string]$OtherGroup)
    $name = 'Global\CPPEK-TunnelGuard-v1'
    $lock = $null
    $stop = $null
    try {
        if (-not [Threading.Mutex]::TryOpenExisting($name, [ref]$lock)) { return 'not-running' }
        $others = @(Get-NetFirewallRule -PolicyStore PersistentStore -ErrorAction Stop | Where-Object { $_.Group -eq $OtherGroup })
        if ($others.Count) { return 'still-running-for-other-rules' }
        if (-not [Threading.EventWaitHandle]::TryOpenExisting("$name-Stop", [ref]$stop)) {
            [Console]::Error.WriteLine('WARNING: An older Watch-WindowsTunnelGuard.ps1 is running that cannot be asked to stop. Close its window.')
            return 'close-its-window'
        }
        [void]$stop.Set()
        $free = $false
        try { $free = $lock.WaitOne(40000) } catch [Threading.AbandonedMutexException] { $free = $true }
        if ($free) {
            $lock.ReleaseMutex()
            return 'stopped'
        }
        [Console]::Error.WriteLine('WARNING: Watch-WindowsTunnelGuard.ps1 did not stop within 40 seconds. Remove continues; close the watcher window.')
        return 'close-its-window'
    } catch {
        [Console]::Error.WriteLine("WARNING: Could not check for a running Watch-WindowsTunnelGuard.ps1 ($($_.Exception.Message)). If one is open, close its window.")
        return 'unknown'
    } finally {
        if ($null -ne $stop) { $stop.Dispose() }
        if ($null -ne $lock) { $lock.Dispose() }
    }
}

function Get-KeptFiles {
    # Remove deletes rules, not files. Say where this kit's logs and firewall backups are.
    try {
        $files = @(Get-ChildItem -LiteralPath $LogDirectory -Filter 'CPPEK-*' -ErrorAction Stop | Where-Object { -not $_.PSIsContainer })
        [pscustomobject][ordered]@{
            Directory = $LogDirectory
            Logs      = @($files | Where-Object { $_.Extension -eq '.jsonl' }).Count
            Backups   = @($files | Where-Object { $_.Extension -eq '.wfw' }).Count
            Note      = 'Kept on purpose. They are named CPPEK-*.jsonl and CPPEK-*.wfw; delete them yourself if you no longer need them.'
        }
    } catch {
        $null
    }
}
# End of the shared uninstall helpers.

function Get-GuardStatus {
    param($Plan)

    $persisted = @(Get-PolicySet 'PersistentStore')
    $active = @(Get-PolicySet 'ActiveStore')
    $ownedPersisted = @($persisted | Where-Object { Test-OwnedRule $_ })
    $bootTime = $null
    try {
        $system = Get-CimInstance -ClassName Win32_OperatingSystem -Property LastBootUpTime -ErrorAction Stop
        $bootTime = $system.LastBootUpTime.ToUniversalTime().ToString('o')
    } catch {
        # Boot time is supplementary evidence.
    }

    $prerequisites = $null
    $matched = $null
    if ($null -ne $Plan) {
        $prerequisites = Get-GuardPrerequisites $Plan
        $coverageOk = $AllowUncoveredPhysicalAdapters.IsPresent -or $prerequisites.AllActivePhysicalCovered
        $matched = $coverageOk -and (Test-RulesMatch $persisted $Plan $true) -and (Test-RulesMatch $active $Plan $true)
    }
    $protection = Get-GuardProtection $ownedPersisted $KnownNames
    [pscustomobject]@{
        Status = 'policy-observed'
        ObservedAtUtc = [DateTime]::UtcNow.ToString('o')
        BootTimeUtc = $bootTime
        GuardState = $protection.State
        ProtectionText = $protection.Text
        MissingRules = @($protection.MissingRules)
        UncoveredAdapters = @($protection.UncoveredAdapters)
        PersistentRules = @($ownedPersisted | Select-Object Name, Enabled, Direction, Action)
        ActiveRules = @($active | Where-Object { Test-OwnedRule $_ } | Select-Object Name, Enabled, Direction, Action)
        ForeignOrUnexpectedRules = @($persisted + $active | Where-Object { -not (Test-OwnedRule $_) } |
            ForEach-Object { $_.Name } | Sort-Object -Unique)
        ConfigurationMatched = $matched
        Prerequisites = $prerequisites
        EffectiveBlockVerified = $false
    }
}

function Assert-Elevated {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    try {
        $principal = [Security.Principal.WindowsPrincipal]::new($identity)
        if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
            throw 'Open an elevated PowerShell console on the local Windows computer.'
        }
        return $identity.User
    } finally {
        $identity.Dispose()
    }
}

if ($Action -eq 'Preview') {
    $plan = New-RulePlan
    if (-not $DhcpServer) {
        $dhcpAliases = @(Get-DhcpEnabledAliases $plan.InterfaceAliases)
        if ($dhcpAliases.Count) {
            [Console]::Error.WriteLine("WARNING: DHCP is enabled on $($dhcpAliases.Count) selected adapter(s) but no -DhcpServer was given. Install will refuse to continue because lease renewal would be blocked and the network could drop. $DhcpGuidance")
        }
    }
    $plan | ConvertTo-Json -Depth 8
    return
}

Import-Module NetSecurity -ErrorAction Stop
if ($Action -eq 'Status') {
    $plan = $null
    if (
        $PSBoundParameters.ContainsKey('InterfaceAlias') -or $IncludeAllPhysicalAdapters -or
        $PSBoundParameters.ContainsKey('UpstreamAddress') -or $PSBoundParameters.ContainsKey('UpstreamPort') -or
        $PSBoundParameters.ContainsKey('UpstreamProtocol') -or $PSBoundParameters.ContainsKey('DhcpServer')
    ) {
        $plan = New-RulePlan
    }
    $status = Get-GuardStatus $plan
    $status | ConvertTo-Json -Depth 8
    if ($status.ConfigurationMatched -eq $false) { exit 2 }
    return
}

$operatorSid = Assert-Elevated

Assert-SafeElevatedScriptPath -WarnOnly:($Action -in @('Remove', 'Suspend'))
$plan = if ($Action -eq 'Install') { New-RulePlan } else { $null }

$watcherResult = if ($Action -eq 'Remove') { Stop-KitWatcher 'CPPEK-LanDnsGuard-v1' } else { $null }
$logPath = $null
$logStream = $null
$logWriter = $null
$mutex = $null
$ownsMutex = $false
$created = @()
$undoPlan = $null
$unfinished = $false
$FinishUpdate = 'Run -Action Update again with -UpstreamAddress, -UpstreamPort and -UpstreamProtocol to finish it.'
$exitCode = 0
try {
    $mutex = [Threading.Mutex]::new($false, "Global\$Group")
    try {
        # A running Watch-WindowsTunnelGuard.ps1 takes this lock for a second or so on every check.
        # Resume must wait too. Otherwise a routine poll can leave the group suspended.
        # Install still fails immediately on contention. Recheck the rules only after acquisition.
        $ownsMutex = $mutex.WaitOne($(if ($Action -in @('Suspend', 'Remove', 'Resume', 'Update')) { 15000 } else { 0 }))
    } catch [Threading.AbandonedMutexException] {
        $ownsMutex = $true
    }
    if (-not $ownsMutex) { throw 'Another operation is already managing these rules.' }
    # Update leaves a switch-off by hand as it is.
    if ($Action -ne 'Update') { Set-ReleaseMark ($Action -eq 'Suspend') }

    try {
        $logDir = Assert-UnlinkedLocalDirectory -Path $LogDirectory -Label 'LogDirectory'
        $logName = 'CPPEK-KillSwitch-{0}-{1}.jsonl' -f [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ'), [Guid]::NewGuid().ToString('N')
        $logPath = Join-Path $logDir $logName
        $logStream = [IO.File]::Open($logPath, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::Read)
        Set-PrivateFileAcl -FilePath $logPath -OperatorSid $operatorSid
        $logWriter = [IO.StreamWriter]::new($logStream, [Text.UTF8Encoding]::new($false))
        $logWriter.AutoFlush = $true
    } catch {
        $logProblem = $_.Exception.Message
        if ($null -ne $logStream) {
            Close-GuardLog $logStream
            if ($logPath) {
                try { [IO.File]::Delete($logPath) } catch {
                    [Console]::Error.WriteLine("WARNING: Could not clean up the empty log: $($_.Exception.Message)")
                }
            }
        }
        $logStream = $null
        $logWriter = $null
        $logPath = $null
        if ($Action -notin @('Remove', 'Suspend')) { throw }
        [Console]::Error.WriteLine("WARNING: No log is written for this ${Action}: $logProblem")
    }
    Write-GuardLog 'started' @{ PolicyGroup = $Group; HostVersion = [Environment]::OSVersion.Version.ToString() }

    if ($Action -eq 'Remove') {
        $removed = @(Remove-OwnedRules $KnownNames)
        $status = Get-GuardStatus $null
        if (@($status.PersistentRules).Count -or @($status.ActiveRules).Count) {
            throw 'Some managed rules remain visible. Inspect Status and retry Remove locally.'
        }
        Clear-WatcherSuspensionRecord
        $remaining = @($status.ForeignOrUnexpectedRules)
        if ($remaining.Count) {
            Write-GuardLog 'removed-other-rules-remain' @{ RemovedRuleCount = $removed.Count; Rules = $removed; RemainingRuleCount = $remaining.Count }
            [pscustomobject][ordered]@{
                Status         = 'removed-other-rules-remain'
                RemovedRules   = $removed
                RemainingRules = $remaining
                NextStep       = "These rules use the group $Group or the names of this kit, but were not created by this script exactly as listed, so Remove left them in place. They may still block traffic. Check them in wf.msc (Outbound Rules, Filter by Group) or with Get-NetFirewallRule, and delete the ones you recognise with Remove-NetFirewallRule -PolicyStore PersistentStore -Name <name>. See WINDOWS-KILL-SWITCH.md."
                Watcher        = $watcherResult
                KeptFiles      = (Get-KeptFiles)
                LogPath        = $logPath
            } | ConvertTo-Json -Depth 5
            $exitCode = 2
        } else {
            Write-GuardLog 'removed' @{ RemovedRuleCount = $removed.Count; Rules = $removed }
            [pscustomobject][ordered]@{
                Status       = 'removed'
                RemovedRules = $removed
                Watcher      = $watcherResult
                KeptFiles    = (Get-KeptFiles)
                LogPath      = $logPath
            } | ConvertTo-Json -Depth 5
        }
    } elseif ($Action -eq 'Suspend') {
        $persisted = @(Get-PolicySet 'PersistentStore')
        $ownedPersisted = @($persisted | Where-Object { Test-OwnedRule $_ })
        $suspended = @()
        foreach ($rule in $ownedPersisted) {
            if ([string]$rule.Enabled -eq 'True') {
                Disable-NetFirewallRule -PolicyStore PersistentStore -Name $rule.Name -ErrorAction Stop | Out-Null
                $suspended += $rule.Name
            }
        }
        $persistedAfter = @(Get-PolicySet 'PersistentStore')
        $activeAfter = @(Get-PolicySet 'ActiveStore')
        $stillEnabledOwned = @($persistedAfter + $activeAfter | Where-Object { (Test-OwnedRule $_) -and [string]$_.Enabled -eq 'True' })
        if ($stillEnabledOwned.Count) {
            throw 'Some managed rules remain enabled after Suspend. Inspect Status and retry locally.'
        }
        $ownedAfter = @($persistedAfter | Where-Object { Test-OwnedRule $_ })
        $guardState = (Get-GuardProtection $ownedAfter $KnownNames).State
        Clear-WatcherSuspensionRecord
        $remainingEnabled = @($persistedAfter + $activeAfter | Where-Object {
            -not (Test-OwnedRule $_) -and [string]$_.Enabled -eq 'True'
        } | ForEach-Object { [string]$_.Name } | Sort-Object -Unique)
        if ($remainingEnabled.Count) {
            Write-GuardLog 'suspended-other-rules-remain' @{ SuspendedCount = $suspended.Count; Rules = $suspended; RemainingEnabledCount = $remainingEnabled.Count }
            [pscustomobject][ordered]@{
                Status                = 'suspended-other-rules-remain'
                GuardState            = $guardState
                SuspendedRules        = $suspended
                OwnedRuleCount        = $ownedAfter.Count
                RemainingEnabledRules = $remainingEnabled
                NextStep              = "These rules use the group $Group or the names of this kit, were not modified by Suspend, and remain enabled so they may still block traffic. Check them in wf.msc (Outbound Rules, Filter by Group) or with Get-NetFirewallRule. See WINDOWS-KILL-SWITCH.md."
                LogPath               = $logPath
            } | ConvertTo-Json -Depth 5
            $exitCode = 2
        } else {
            if ($ownedAfter.Count -eq 0) {
                $statusName = 'not-installed'
                # Another program may have deleted the rules after they were switched off.
                $suspended = @()
                Write-GuardLog 'suspend-not-installed' @{}
            } elseif ($suspended.Count -eq 0) {
                $statusName = 'already-suspended'
                Write-GuardLog $statusName @{ OwnedRuleCount = $ownedAfter.Count }
            } else {
                $statusName = 'suspended'
                Write-GuardLog $statusName @{ SuspendedCount = $suspended.Count; Rules = $suspended }
            }
            [pscustomobject][ordered]@{
                Status         = $statusName
                GuardState     = $guardState
                SuspendedRules = $suspended
                OwnedRuleCount = $ownedAfter.Count
                LogPath        = $logPath
            } | ConvertTo-Json -Depth 5
        }
    } elseif ($Action -eq 'Resume') {
        $persisted = @(Get-PolicySet 'PersistentStore')
        $active = @(Get-PolicySet 'ActiveStore')
        $foreign = @($persisted + $active | Where-Object { -not (Test-OwnedRule $_) } | ForEach-Object { [string]$_.Name } | Sort-Object -Unique)
        if ($foreign.Count) {
            throw 'Cannot Resume: foreign or modified rules exist in this namespace. Inspect Status first.'
        }
        $ownedPersisted = @($persisted | Where-Object { Test-OwnedRule $_ })
        $missing = @(if ($ownedPersisted.Count) { Get-MissingRuleNames $ownedPersisted $KnownNames })
        if ($ownedPersisted.Count -eq 0) {
            Write-GuardLog 'not-installed' @{}
            [pscustomobject][ordered]@{
                Status     = 'not-installed'
                GuardState = 'not-installed'
                Armed      = $false
                LogPath    = $logPath
            } | ConvertTo-Json -Depth 5
            $exitCode = 2
        } elseif (($missing -join ',') -ceq "$Group-UnfinishedUpdate") {
            throw "Cannot Resume: an upstream change was stopped halfway, so these rules would block the upstream as well. Nothing was changed. $FinishUpdate"
        } elseif ($missing.Count) {
            throw "Cannot Resume: $($missing.Count) rule(s) of the kill switch are missing ($($missing -join ', ')), so it would not protect fully. Nothing was changed. Run -Action Remove, then -Action Install."
        } elseif ($RequireActiveTunnel -and -not (Test-ActiveTunnelRoutePresent)) {
            Write-GuardLog 'resume-deferred-no-tunnel' @{ OwnedRuleCount = $ownedPersisted.Count }
            [pscustomobject][ordered]@{
                Status     = 'deferred-no-tunnel'
                GuardState = (Get-GuardProtection $ownedPersisted $KnownNames).State
                Armed      = $false
                LogPath    = $logPath
            } | ConvertTo-Json -Depth 5
            $exitCode = 2
        } else {
            $toEnable = @($ownedPersisted | Where-Object { [string]$_.Enabled -ne 'True' } | ForEach-Object { $_.Name })
            if ($toEnable.Count) {
                Enable-NetFirewallRule -PolicyStore PersistentStore -Name $toEnable -ErrorAction Stop | Out-Null
            }
            $persistedAfter = @(Get-PolicySet 'PersistentStore' | Where-Object { Test-OwnedRule $_ })
            $activeAfter = @(Get-PolicySet 'ActiveStore' | Where-Object { Test-OwnedRule $_ })
            $unarmed = @($persistedAfter + $activeAfter | Where-Object { [string]$_.Enabled -ne 'True' })
            if ($persistedAfter.Count -ne $ownedPersisted.Count -or $activeAfter.Count -ne $ownedPersisted.Count -or $unarmed.Count) {
                throw 'Verification after resuming firewall rules failed.'
            }
            Clear-WatcherSuspensionRecord
            $statusName = if ($toEnable.Count) { 'resumed' } else { 'already-armed' }
            $protection = Get-GuardProtection $persistedAfter $KnownNames
            Write-GuardLog $statusName @{ ResumedCount = $toEnable.Count; OwnedRuleCount = $ownedPersisted.Count; GuardState = $protection.State }
            [pscustomobject][ordered]@{
                Status            = $statusName
                ResumedRules      = $toEnable
                OwnedRuleCount    = $ownedPersisted.Count
                GuardState        = $protection.State
                ProtectionText    = $protection.Text
                UncoveredAdapters = @($protection.UncoveredAdapters)
                Armed             = ($protection.State -eq 'armed')
                LogPath           = $logPath
            } | ConvertTo-Json -Depth 5
            if ($protection.State -ne 'armed') { $exitCode = 2 }
        }
    } elseif ($Action -eq 'Update') {
        if (-not $UpstreamAddress) { throw 'Supply the new -UpstreamAddress (and -UpstreamPort or -UpstreamProtocol if they changed).' }
        foreach ($name in 'InterfaceAlias', 'IncludeAllPhysicalAdapters', 'DhcpServer') {
            if ($PSBoundParameters.ContainsKey($name)) {
                throw "-Action Update only changes the upstream. To change -$name, run -Action Remove, then -Action Install."
            }
        }
        $persisted = @(Get-PolicySet 'PersistentStore')
        if (-not $persisted.Count) { throw 'The kill switch is not installed. Nothing was changed. Use -Action Install.' }
        $enabledCount = @($persisted | Where-Object { [string]$_.Enabled -eq 'True' }).Count
        $enabled = $enabledCount -gt 0
        $gaps = @(Get-MissingRuleNames $persisted $KnownNames)
        $unfinished = "$Group-UnfinishedUpdate" -cin $gaps
        if ($unfinished -and $gaps.Count -eq 1 -and -not ($PSBoundParameters.ContainsKey('UpstreamPort') -and $PSBoundParameters.ContainsKey('UpstreamProtocol'))) {
            throw "Nothing was changed: an earlier upstream change was stopped halfway, so the old port and protocol are not known. $FinishUpdate"
        }
        $oldPlan = if ($unfinished) { if ($gaps.Count -eq 1) { Get-UnfinishedPlan $persisted $enabled } } else { Get-InstalledPlan $persisted }
        if ($null -eq $oldPlan) { $unfinished = $false }
        if ($null -eq $oldPlan -or -not ($unfinished -or (Test-RulesMatch $persisted $oldPlan $enabled))) {
            throw 'Nothing was changed: the installed rules are incomplete, edited, or only partly switched on. Run -Action Remove, then -Action Install.'
        }
        $newPlan = if ($unfinished) { $oldPlan } else { New-PlanFor -InterfaceAlias $oldPlan.InterfaceAliases -UpstreamAddress $UpstreamAddress `
            -UpstreamPort $(if ($PSBoundParameters.ContainsKey('UpstreamPort')) { $UpstreamPort } else { $oldPlan.UpstreamPort }) `
            -UpstreamProtocol $(if ($PSBoundParameters.ContainsKey('UpstreamProtocol')) { $UpstreamProtocol } else { $oldPlan.UpstreamProtocol }) `
            -DhcpServer $oldPlan.DhcpServers }
        $same = -not $unfinished -and $newPlan.UpstreamAddress -ceq $oldPlan.UpstreamAddress -and $newPlan.UpstreamPort -eq $oldPlan.UpstreamPort -and
            $newPlan.UpstreamProtocol -ceq $oldPlan.UpstreamProtocol
        if (-not $same) {
            if (-not $unfinished) { $undoPlan = $oldPlan }
            Switch-RulePlan $newPlan $enabled
            $undoPlan = $null
            $unfinished = $false
        }
        $protection = Get-GuardProtection @(Get-PolicySet 'PersistentStore') $KnownNames
        $statusName = if ($same) { 'already-current' } else { 'updated' }
        Write-GuardLog $statusName @{ GuardState = $protection.State }
        [pscustomobject][ordered]@{
            Status            = $statusName
            GuardState        = $protection.State
            ProtectionText    = $protection.Text
            UncoveredAdapters = @($protection.UncoveredAdapters)
            LogPath           = $logPath
        } | ConvertTo-Json -Depth 5
        if ($protection.State -eq 'partial') { $exitCode = 2 }
    } else {
        $prereq = Get-GuardPrerequisites $plan
        if (-not $AllowUncoveredPhysicalAdapters -and -not $prereq.AllActivePhysicalCovered) {
            throw "Uncovered active physical adapters detected ($($prereq.OtherActivePhysicalAdapters -join ', ')). Include all active physical adapters (or use -IncludeAllPhysicalAdapters) so traffic cannot bypass the guard."
        }
        if (-not $DhcpServer) {
            $dhcpAliases = @(Get-DhcpEnabledAliases $plan.InterfaceAliases)
            if ($dhcpAliases.Count) {
                throw "DHCP is enabled on $($dhcpAliases.Count) selected adapter(s) but no -DhcpServer was given; lease renewal would be blocked and the network could drop. $DhcpGuidance"
            }
        }
        Write-GuardLog 'preflight' @{
            Profiles = $prereq.Profiles
            SelectedAdapterCount = @($prereq.PhysicalAdapters).Count
            OtherActivePhysicalAdapterCount = @($prereq.OtherActivePhysicalAdapters).Count
            ActiveVirtualNonTunnelAdapterCount = @($prereq.ActiveVirtualNonTunnelAdapters).Count
        }
        Write-GuardLog 'planned' (Get-RedactedPlanSummary $plan)

        $persisted = @(Get-PolicySet 'PersistentStore')
        $active = @(Get-PolicySet 'ActiveStore')
        if (@($persisted).Count -or @($active).Count) {
            if ((Test-RulesMatch $persisted $plan $true) -and (Test-RulesMatch $active $plan $true)) {
                $status = Get-GuardStatus $plan
                Write-GuardLog 'already-installed' @{ ConfigurationMatched = $status.ConfigurationMatched; RuleCount = @($status.ActiveRules).Count }
                [pscustomobject]@{ Status = 'already-installed'; LogPath = $logPath; Policy = $status } | ConvertTo-Json -Depth 8
                return
            }
            if (Test-RulesMatch $persisted $plan $false) {
                throw 'The managed namespace already contains suspended rules matching this plan. Run -Action Resume to arm them, or -Action Remove first.'
            }
            throw 'The managed namespace already contains a different, incomplete, or foreign policy. Inspect Status before changing it.'
        }
        foreach ($entry in $plan.Rules) {
            $params = @{
                PolicyStore = 'PersistentStore'; Name = $entry.Name; DisplayName = $entry.Name
                Group = $Group; Description = $Owner; Enabled = 'False'; Direction = 'Outbound'
                Action = 'Block'; Profile = 'Any'; InterfaceAlias = [string[]]$plan.InterfaceAliases
                RemoteAddress = [string[]]$entry.RemoteAddresses
            }
            if ($entry.Protocol -ne 'Any') { $params.Protocol = $entry.Protocol }
            if (@($entry.RemotePorts).Count) { $params.RemotePort = [string[]]$entry.RemotePorts }
            if (@($entry.LocalPorts).Count) { $params.LocalPort = [string[]]$entry.LocalPorts }
            $created += $entry.Name
            New-NetFirewallRule @params -ErrorAction Stop | Out-Null
        }
        if (-not (Test-RulesMatch @(Get-PolicySet 'PersistentStore') $plan $false)) {
            throw 'The staged firewall filters differ from the plan.'
        }
        Write-GuardLog 'staged' @{ RuleNames = $created; Enabled = $false }
        Enable-NetFirewallRule -PolicyStore PersistentStore -Name $created -ErrorAction Stop | Out-Null

        $status = Get-GuardStatus $plan
        if ($status.ConfigurationMatched -ne $true) { throw 'The effective firewall filters differ from the plan.' }
        Write-GuardLog 'installed' @{ ConfigurationMatched = $status.ConfigurationMatched; RuleCount = @($status.ActiveRules).Count }
        [pscustomobject]@{ Status = 'installed'; LogPath = $logPath; Policy = $status } | ConvertTo-Json -Depth 8
    }
} catch {
    $original = $_
    $rollback = 'not-required'
    if ($created.Count) {
        try {
            Remove-OwnedRules $created | Out-Null
            $remaining = @(Get-PolicySet 'PersistentStore') + @(Get-PolicySet 'ActiveStore')
            if (@($remaining | Where-Object { $_.Name -cin $created -and (Test-OwnedRule $_) }).Count) {
                throw 'Some rules created by this attempt remain visible.'
            }
            $rollback = 'completed'
        } catch {
            $rollback = 'incomplete-run-Remove-locally'
        }
    }
    if ($unfinished) { $rollback = "not possible, so the network may stay blocked. $FinishUpdate" }
    $unfinished = $false
    if ($null -ne $undoPlan) {
        $back, $undoPlan = $undoPlan, $null
        try {
            Switch-RulePlan $back $enabled
            $rollback = 'completed'
        } catch {
            # Do not open anything to get out of this. The rules that are on stay on.
            $rollback = "incomplete, so the network may stay blocked. $FinishUpdate"
        }
    }
    try {
        Write-GuardLog 'failed' @{ Rollback = $rollback; ErrorType = $original.Exception.GetType().Name }
    } catch {
        # Report the log path and rollback finding even if the log disk failed.
    }
    $logText = if ($logPath) { $logPath } else { 'none' }
    throw "$($original.Exception.Message) Rollback: $($rollback.TrimEnd('.')). Log: $logText"
} finally {
    # Ctrl+C skips the catch block above. Say first what to do if this is cut off as well, then go
    # back to the old upstream.
    if ($unfinished -or $null -ne $undoPlan) { [Console]::Error.WriteLine("WARNING: The upstream change was stopped. If the network stays blocked: $FinishUpdate") }
    if ($null -ne $undoPlan) {
        try {
            Switch-RulePlan $undoPlan $enabled
            [Console]::Error.WriteLine('The old upstream is back.')
        } catch { [Console]::Error.WriteLine("WARNING: Going back failed. $FinishUpdate") }
    }
    if ($ownsMutex) { $mutex.ReleaseMutex() }
    if ($null -ne $mutex) { $mutex.Dispose() }
    if ($null -ne $logWriter) { Close-GuardLog $logWriter } else { Close-GuardLog $logStream }
}
if ($exitCode -ne 0) { exit $exitCode }
