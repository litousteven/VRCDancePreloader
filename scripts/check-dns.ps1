param(
    [string[]]$Domains = @('api.pypy.dance', 'cdn.pypy.dance', 'api.udon.dance', 'api.wannadance.online', 'api.dudufit.dance')
)

foreach ($domain in $Domains) {
    try {
        $ips = [System.Net.Dns]::GetHostAddresses($domain) |
            ForEach-Object { $_.IPAddressToString } |
            Select-Object -Unique
        if ($ips -contains '127.0.0.1') {
            Write-Host "[OK]   $domain => $($ips -join ', ')" -ForegroundColor Green
        } else {
            Write-Host "[WARN] $domain => $($ips -join ', ')  (未指向 127.0.0.1)" -ForegroundColor Yellow
        }
    } catch {
        Write-Host "[FAIL] $domain => 解析失败: $($_.Exception.Message)" -ForegroundColor Red
    }
}
