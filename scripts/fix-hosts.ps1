[CmdletBinding()]
param(
    [switch]$NoRestart,
    [switch]$StopUU,
    [string]$HostsPath,
    [string]$ConfigPath
)

$ErrorActionPreference = 'Stop'

function Test-IsAdmin {
    try {
        $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
        $principal = New-Object Security.Principal.WindowsPrincipal($identity)
        return $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    } catch {
        return $false
    }
}

$systemHosts = Join-Path $env:WINDIR 'System32\drivers\etc\hosts'
if (-not $HostsPath) {
    $HostsPath = $systemHosts
}
$HostsPath = [System.IO.Path]::GetFullPath($HostsPath)
$isSystemHosts = ($HostsPath -ieq [System.IO.Path]::GetFullPath($systemHosts))

if ($isSystemHosts -and -not (Test-IsAdmin)) {
    Write-Host '需要管理员权限，正在请求 UAC 提权...'
    $argLine = "-NoProfile -ExecutionPolicy Bypass -NoExit -File `"$PSCommandPath`""
    if ($NoRestart) { $argLine += ' -NoRestart' }
    if ($StopUU) { $argLine += ' -StopUU' }
    if ($ConfigPath) { $argLine += " -ConfigPath `"$ConfigPath`"" }
    $elevated = Start-Process -FilePath 'powershell.exe' -ArgumentList $argLine -Verb RunAs -Wait -PassThru
    exit $elevated.ExitCode
}

$scriptDir = $PSScriptRoot
$hostsModeScript = Join-Path $scriptDir 'hosts-mode.ps1'
if (-not (Test-Path -LiteralPath $hostsModeScript)) {
    throw "找不到 hosts-mode.ps1: $hostsModeScript"
}

Write-Host '[1/5] 关闭雷神加速器...'
$leigodProcesses = @(Get-Process -Name 'leigod', 'leishenSdk' -ErrorAction SilentlyContinue)
if ($leigodProcesses.Count -gt 0) {
    foreach ($proc in $leigodProcesses) {
        Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
    }
    Write-Host "  已结束 $($leigodProcesses.Count) 个雷神进程"
} else {
    Write-Host '  未发现雷神进程'
}

if ($StopUU) {
    $uuProcesses = @(Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -match '^(uu_|UUBooster|UUGameBooster)' })
    foreach ($proc in $uuProcesses) {
        Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
    }
    Write-Host "  已尝试结束 $($uuProcesses.Count) 个 UU 进程"
}

Write-Host '[2/5] 等待 hosts 文件解锁...'
$unlocked = $false
for ($i = 0; $i -lt 30; $i++) {
    try {
        $fs = [System.IO.FileStream]::new(
            $HostsPath,
            [System.IO.FileMode]::Open,
            [System.IO.FileAccess]::Read,
            [System.IO.FileShare]::ReadWrite
        )
        $fs.Close()
        $unlocked = $true
        break
    } catch {
        Start-Sleep -Milliseconds 500
    }
}
if (-not $unlocked) {
    throw "hosts 文件仍被占用：$HostsPath。请确认雷神、UU 或安全软件已退出后重试。"
}

Write-Host '[3/5] 写入 hosts 托管条目...'
$applyArgs = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $hostsModeScript, '-Action', 'apply', '-HostsPath', $HostsPath)
if ($ConfigPath) {
    $applyArgs += @('-ConfigPath', $ConfigPath)
}
& powershell.exe @applyArgs
if ($LASTEXITCODE -ne 0) {
    throw "hosts 脚本执行失败，退出码 $LASTEXITCODE"
}

Write-Host '[4/5] 刷新 DNS 并验证解析...'
try {
    & ipconfig.exe /flushdns | Out-Null
} catch {
}
foreach ($domain in @('api.pypy.dance', 'cdn.pypy.dance', 'api.udon.dance')) {
    try {
        $ips = [System.Net.Dns]::GetHostAddresses($domain) | ForEach-Object { $_.IPAddressToString }
        if ($ips -contains '127.0.0.1') {
            Write-Host "  $domain => $($ips -join ', ') OK"
        } else {
            Write-Host "  $domain => $($ips -join ', ') (未指向 127.0.0.1)" -ForegroundColor Yellow
        }
    } catch {
        Write-Host "  $domain => 解析失败: $($_.Exception.Message)" -ForegroundColor Yellow
    }
}

if (-not $NoRestart) {
    Write-Host '[5/5] 重启预加载器...'
    $candidates = @(
        (Join-Path (Split-Path -Parent $scriptDir) 'VRCDancePreloader.exe'),
        (Join-Path (Split-Path -Parent $scriptDir) 'dist\VRCDancePreloader.exe'),
        'D:\Program Files\VRCDancePreloader\VRCDancePreloader.exe'
    )
    $exe = $candidates | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
    if ($exe) {
        Get-Process -Name 'VRCDancePreloader' -ErrorAction SilentlyContinue | ForEach-Object {
            Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue
        }
        Start-Sleep -Milliseconds 800
        Start-Process -FilePath $exe -WorkingDirectory (Split-Path -Parent $exe) | Out-Null
        Start-Sleep -Seconds 3
        $proc = Get-Process -Name 'VRCDancePreloader' -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($proc) {
            $listenPorts = @(Get-NetTCPConnection -State Listen -OwningProcess $proc.Id -ErrorAction SilentlyContinue |
                Where-Object { $_.LocalPort -in 80, 443 } |
                ForEach-Object { $_.LocalPort })
            if ($listenPorts -contains 80 -and $listenPorts -contains 443) {
                Write-Host "  预加载器已重启 (PID $($proc.Id))，正在监听 80/443" -ForegroundColor Green
            } else {
                Write-Host "  预加载器已启动 (PID $($proc.Id))，但 80/443 监听未就绪，请检查设置页" -ForegroundColor Yellow
            }
        } else {
            Write-Host '  预加载器启动失败，请手动启动' -ForegroundColor Yellow
        }
    } else {
        Write-Host '  未找到 VRCDancePreloader.exe，请手动启动' -ForegroundColor Yellow
    }
} else {
    Write-Host '[5/5] 跳过重启预加载器'
}

Write-Host '完成。'
