[CmdletBinding()]
param(
    [ValidateSet('apply', 'restore', 'status')]
    [string]$Action = 'status',

    # Optional explicit config path. By default config.yaml next to the
    # application directory (parent of this script directory) is used.
    [string]$ConfigPath,

    # Optional explicit hosts file path. Intended for testing; by default the
    # Windows system hosts file is used.
    [string]$HostsPath,

    # Optional explicit host list overriding config.yaml intercepted-sites.
    [string[]]$Hosts
)

$ErrorActionPreference = 'Stop'

$StartMarker = '# >>> VRCDancePreloader hosts mode >>>'
$EndMarker = '# <<< VRCDancePreloader hosts mode <<<'
$DisabledPrefix = '# [vrcdp-hosts-mode-disabled] '
$BilibiliHostSuffixes = @('bilibili.com', 'b23.tv', 'xin.moe', 'hdslb.com', 'biliapi.net', 'bilivideo.com', 'bilivideo.cn')

$DefaultSites = @(
    'jd.pypy.moe',
    'api.pypy.dance',
    'api.udon.dance',
    'api.wannadance.online',
    'api.dudufit.dance'
)

function Test-IsAdmin {
    try {
        $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
        $principal = New-Object Security.Principal.WindowsPrincipal($identity)
        return $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    } catch {
        return $false
    }
}

function Test-IsBilibiliHost {
    param([string]$HostName)
    $hostName = $HostName.Trim().ToLowerInvariant()
    foreach ($suffix in $BilibiliHostSuffixes) {
        if ($hostName -eq $suffix -or $hostName.EndsWith('.' + $suffix)) {
            return $true
        }
    }
    return $false
}

function Resolve-ConfigPath {
    param([string]$Explicit)
    if ($Explicit) {
        if (-not (Test-Path -LiteralPath $Explicit)) {
            throw "Config file not found: $Explicit"
        }
        return (Resolve-Path -LiteralPath $Explicit).Path
    }
    $scriptDir = $PSScriptRoot
    $parentDir = Split-Path -Parent $scriptDir
    $currentDir = (Get-Location).Path
    $candidates = @(
        (Join-Path $scriptDir 'config.yaml'),
        (Join-Path $parentDir 'config.yaml'),
        (Join-Path $parentDir 'dist\config.yaml'),
        (Join-Path $currentDir 'config.yaml'),
        (Join-Path $currentDir 'dist\config.yaml')
    )
    foreach ($candidate in $candidates) {
        if (Test-Path -LiteralPath $candidate) {
            return (Resolve-Path -LiteralPath $candidate).Path
        }
    }
    # Fallback: look near the script (e.g. scripts/ next to dist/).
    if ($parentDir -and (Test-Path -LiteralPath $parentDir)) {
        $found = Get-ChildItem -LiteralPath $parentDir -Filter 'config.yaml' -File -Recurse -Depth 2 -ErrorAction SilentlyContinue |
            Sort-Object LastWriteTime -Descending |
            Select-Object -First 1
        if ($found) {
            return $found.FullName
        }
    }
    return $null
}

function Get-InterceptedSites {
    param([string]$Path, [string[]]$Override)

    if ($Override -and $Override.Count -gt 0) {
        $result = @()
        foreach ($item in $Override) {
            $value = $item.Trim().ToLowerInvariant()
            if (-not $value) { continue }
            if (Test-IsBilibiliHost $value) {
                Write-Warning "Ignoring Bilibili host (not managed by this script): $value"
                continue
            }
            $result += $value
        }
        return @($result | Select-Object -Unique)
    }

    $sites = @()
    $parsedSection = $false
    if ($Path -and (Test-Path -LiteralPath $Path)) {
        $lines = Get-Content -LiteralPath $Path -ErrorAction Stop
        $inHijack = $false
        $inSites = $false
        foreach ($line in $lines) {
            $trimmed = $line.Trim()
            if ($trimmed -eq '' -or $trimmed.StartsWith('#')) { continue }

            if ($line -match '^\S') {
                if ($line -match '^hijack:\s*(#.*)?$') {
                    $inHijack = $true
                    $inSites = $false
                    continue
                }
                if ($inHijack) { break }
                continue
            }
            if (-not $inHijack) { continue }

            if ($trimmed -match '^intercepted-sites:\s*\[(.*)\]\s*(#.*)?$') {
                $parsedSection = $true
                $inSites = $false
                foreach ($part in ($Matches[1] -split ',')) {
                    $value = $part.Trim().Trim('"').Trim("'").ToLowerInvariant()
                    if ($value) { $sites += $value }
                }
                continue
            }
            if ($trimmed -match '^intercepted-sites:\s*(#.*)?$') {
                $parsedSection = $true
                $inSites = $true
                continue
            }
            if ($inSites) {
                if ($trimmed -match '^-\s*(.+)$') {
                    $value = $Matches[1].Trim()
                    $value = ($value -replace '\s+#.*$', '').Trim().Trim('"').Trim("'").ToLowerInvariant()
                    if ($value) { $sites += $value }
                } elseif ($trimmed -match '^[A-Za-z0-9_-]+:') {
                    $inSites = $false
                }
            }
        }
    }

    if (-not $parsedSection) {
        Write-Warning 'No hijack.intercepted-sites found in config.yaml; using built-in defaults.'
        $sites = $DefaultSites
    }

    $valid = @()
    foreach ($site in ($sites | Select-Object -Unique)) {
        if (Test-IsBilibiliHost $site) {
            Write-Warning "Ignoring Bilibili host (not managed by this script): $site"
            continue
        }
        if ($site -match '^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$') {
            $valid += $site
        } else {
            Write-Warning "Ignoring invalid hostname: $site"
        }
    }
    return @($valid)
}

function Read-HostsLines {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) {
        return @()
    }
    return @(Get-Content -LiteralPath $Path -ErrorAction Stop)
}

function Write-HostsLines {
    param([string]$Path, [string[]]$Lines)
    $encoding = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllLines($Path, [string[]]$Lines, $encoding)
}

function Remove-ManagedBlockAndRestore {
    param([string[]]$Lines, [ref]$RemovedCount, [ref]$RestoredCount)

    $output = New-Object System.Collections.Generic.List[string]
    $inBlock = $false
    $removed = 0
    $restored = 0
    foreach ($line in $Lines) {
        $trimmed = $line.Trim()
        if ($trimmed -eq $StartMarker) {
            $inBlock = $true
            $removed++
            continue
        }
        if ($trimmed -eq $EndMarker) {
            if ($inBlock) { $removed++ }
            $inBlock = $false
            continue
        }
        if ($inBlock) {
            $removed++
            continue
        }
        if ($line.StartsWith($DisabledPrefix)) {
            $output.Add($line.Substring($DisabledPrefix.Length))
            $restored++
        } else {
            $output.Add($line)
        }
    }
    $RemovedCount.Value = $removed
    $RestoredCount.Value = $restored
    return @($output.ToArray())
}

function Invoke-Apply {
    param([string]$Path, [string[]]$Sites)

    if ($Sites.Count -eq 0) {
        throw 'No hosts to apply. Check hijack.intercepted-sites in config.yaml.'
    }

    $rawLines = Read-HostsLines -Path $Path
    $removed = 0
    $restored = 0
    $cleanLines = Remove-ManagedBlockAndRestore -Lines $rawLines -RemovedCount ([ref]$removed) -RestoredCount ([ref]$restored)

    $siteSet = New-Object 'System.Collections.Generic.HashSet[string]'
    foreach ($site in $Sites) { [void]$siteSet.Add($site) }

    $output = New-Object System.Collections.Generic.List[string]
    $disabled = 0
    foreach ($line in $cleanLines) {
        $trimmed = $line.Trim()
        if ($trimmed -eq '' -or $trimmed.StartsWith('#')) {
            $output.Add($line)
            continue
        }
        $withoutComment = ($line -split '#', 2)[0]
        $tokens = @($withoutComment -split '\s+' | Where-Object { $_ -ne '' })
        $conflict = $false
        for ($i = 1; $i -lt $tokens.Count; $i++) {
            $hostname = $tokens[$i].Trim().ToLowerInvariant()
            if ($siteSet.Contains($hostname)) {
                $conflict = $true
                break
            }
        }
        if ($conflict) {
            $output.Add($DisabledPrefix + $line)
            $disabled++
        } else {
            $output.Add($line)
        }
    }

    if ($output.Count -gt 0 -and $output[$output.Count - 1].Trim() -ne '') {
        $output.Add('')
    }
    $output.Add($StartMarker)
    foreach ($site in $Sites) {
        $output.Add("127.0.0.1 $site")
    }
    $output.Add($EndMarker)

    Write-HostsLines -Path $Path -Lines $output.ToArray()

    Write-Host "Applied VRCDancePreloader hosts mode to $Path"
    Write-Host ("  hosts: " + ($Sites -join ', '))
    if ($disabled -gt 0) {
        Write-Host "  commented out $disabled existing line(s) resolving these hosts"
    }
    if ($restored -gt 0) {
        Write-Host "  restored $restored previously disabled line(s)"
    }
}

function Invoke-Restore {
    param([string]$Path)

    $rawLines = Read-HostsLines -Path $Path
    $removed = 0
    $restored = 0
    $cleanLines = Remove-ManagedBlockAndRestore -Lines $rawLines -RemovedCount ([ref]$removed) -RestoredCount ([ref]$restored)
    if ($removed -eq 0 -and $restored -eq 0) {
        Write-Host "No VRCDancePreloader hosts entries found in $Path"
        return
    }
    Write-HostsLines -Path $Path -Lines $cleanLines
    Write-Host "Restored $Path (removed $removed managed line(s), restored $restored line(s))"
}

function Invoke-Status {
    param([string]$Path, [string[]]$Sites)

    $rawLines = Read-HostsLines -Path $Path
    $inBlock = $false
    $managed = @()
    $disabled = 0
    foreach ($line in $rawLines) {
        $trimmed = $line.Trim()
        if ($trimmed -eq $StartMarker) { $inBlock = $true; continue }
        if ($trimmed -eq $EndMarker) { $inBlock = $false; continue }
        if ($inBlock) {
            if ($trimmed) { $managed += $trimmed }
        } elseif ($line.StartsWith($DisabledPrefix)) {
            $disabled++
        }
    }

    Write-Host "Hosts file: $Path"
    Write-Host ("Config intercepted-sites: " + ($Sites -join ', '))
    if ($managed.Count -eq 0) {
        Write-Host 'Managed block: not present'
    } else {
        Write-Host 'Managed block:'
        foreach ($entry in $managed) { Write-Host "  $entry" }
    }
    Write-Host "Disabled lines: $disabled"
    if ($ConfigPath -and (Test-Path -LiteralPath $ConfigPath)) {
        $configText = Get-Content -LiteralPath $ConfigPath -Raw -ErrorAction Stop
        if ($configText -match '(?m)^\s*hosts-mode:\s*true\s*(#.*)?$') {
            Write-Host 'config.yaml hosts-mode: true'
        } else {
            Write-Host 'config.yaml hosts-mode: false or missing (set hijack.hosts-mode: true or pass --hosts-mode)'
        }
    }
}

$ConfigPath = Resolve-ConfigPath -Explicit $ConfigPath

$systemHosts = Join-Path $env:WINDIR 'System32\drivers\etc\hosts'
if (-not $HostsPath) {
    $HostsPath = $systemHosts
}
$HostsPath = [System.IO.Path]::GetFullPath($HostsPath)
$isSystemHosts = ($HostsPath -ieq [System.IO.Path]::GetFullPath($systemHosts))

if (($Action -eq 'apply' -or $Action -eq 'restore') -and $isSystemHosts -and -not (Test-IsAdmin)) {
    Write-Host 'Administrator privileges are required; requesting elevation...'
    $arguments = "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`" -Action $Action -HostsPath `"$HostsPath`""
    if ($ConfigPath) {
        $arguments += " -ConfigPath `"$ConfigPath`""
    }
    $elevated = Start-Process -FilePath 'powershell.exe' -ArgumentList $arguments -Verb RunAs -Wait -PassThru
    exit $elevated.ExitCode
}

$sites = @()
if ($Action -eq 'apply' -or $Action -eq 'status') {
    if ($ConfigPath) {
        Write-Host "Config file: $ConfigPath"
    }
    $sites = Get-InterceptedSites -Path $ConfigPath -Override $Hosts
}

switch ($Action) {
    'apply' {
        if ($ConfigPath -and (Test-Path -LiteralPath $ConfigPath)) {
            $text = Get-Content -LiteralPath $ConfigPath -Raw -ErrorAction Stop
            if ($text -notmatch '(?m)^\s*hosts-mode:\s*true\s*(#.*)?$') {
                Write-Warning 'hosts-mode is not enabled in config.yaml. Set hijack.hosts-mode: true or start VRCDancePreloader with --hosts-mode.'
            }
        }
        Invoke-Apply -Path $HostsPath -Sites $sites
    }
    'restore' {
        Invoke-Restore -Path $HostsPath
    }
    'status' {
        Invoke-Status -Path $HostsPath -Sites $sites
    }
}
