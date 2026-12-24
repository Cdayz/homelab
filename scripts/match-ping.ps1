param(
    [ValidateRange(1, 1440)][int]$Minutes = 30,
    [string]$RoomRouter
)
$ErrorActionPreference = 'Stop'
$targets = @('192.168.1.1', '192.168.2.1', '1.1.1.1', '8.8.8.8')
if ($RoomRouter) { $targets += $RoomRouter }
$path = Join-Path $PWD ("match-{0}.csv" -f (Get-Date -Format 'yyyyMMdd-HHmmss-fff'))
Write-Host "Logging to $path"
$probes = foreach ($target in ($targets | Select-Object -Unique)) {
    [pscustomobject]@{
        Address = [ipaddress]::Parse($target)
        Ping = [System.Net.NetworkInformation.Ping]::new()
        Task = $null
    }
}
$clock = [Diagnostics.Stopwatch]::StartNew()
try {
    while ($clock.Elapsed.TotalMinutes -lt $Minutes) {
        $start = $clock.ElapsedMilliseconds
        $stamp = [DateTimeOffset]::Now.ToString('o')
        foreach ($probe in $probes) {
            $probe.Task = $probe.Ping.SendPingAsync($probe.Address, 800)
        }
        $rows = foreach ($probe in $probes) {
            $ms = $null
            try {
                $reply = $probe.Task.GetAwaiter().GetResult()
                $status = $reply.Status.ToString()
                if ($status -eq 'Success') { $ms = $reply.RoundtripTime }
            } catch {
                $status = $_.Exception.GetBaseException().Message
            }
            [pscustomobject]@{ Time = $stamp; Target = $probe.Address.ToString(); Status = $status; RTTms = $ms }
        }
        $rows | Export-Csv -Path $path -Append -NoTypeInformation -Encoding UTF8
        $delay = 1000 - ($clock.ElapsedMilliseconds - $start)
        if ($delay -gt 0) { Start-Sleep -Milliseconds $delay }
    }
} finally {
    foreach ($probe in $probes) { $probe.Ping.Dispose() }
}
