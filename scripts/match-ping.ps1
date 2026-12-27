# match-ping.ps1 — per-second probes of every hop on the game path.
# Запуск на игровом ПК в PowerShell перед игрой:
#   .\scripts\match-ping.ps1 -Minutes 40 [-RoomRouter 192.168.1.50]
# CSV пишется построчно (переживает Ctrl+C), время с таймзоной.
# Стоп — Ctrl+C или сам завершится через -Minutes; в конце сводка.
param(
    [int]$Minutes = 40,
    [string]$RoomRouter = "",
    [double]$IntervalSeconds = 1,
    [string]$OutFile = ""
)

$ErrorActionPreference = "Continue"

if ($OutFile -eq "") {
    $OutFile = "match-ping-" + (Get-Date -Format "yyyyMMdd-HHmm") + ".csv"
}
$outPath = [System.IO.Path]::GetFullPath($OutFile)

function Resolve-IPv4([string]$name) {
    try {
        $a = [System.Net.Dns]::GetHostAddresses($name)
        return $a | Where-Object { $_.AddressFamily -eq [System.Net.Sockets.AddressFamily]::InterNetwork } | Select-Object -First 1
    } catch {
        return $null
    }
}

# --- targets ---
# lan-router 192.168.1.1 — комнатный роутер (первый хоп); если теряется уже он — локальная цепочка
# nucbox 192.168.2.1 — шлюз; теряется дальше lan-router — линк Keenetic-nucbox
# wan-cf / wan-google — прямые якоря ISP (сравнивать с пробами nucbox в Grafana)
# riot-cdn / aws-cdn — TCP 443 до CDN-фронтов Riot (Cloudflare) и Epic (CloudFront/AWS)
# ntp-eu / dns-eu — заграничный UDP direct (не через VPN): отвечает ли вообще и с какой задержкой
$targets = @(
    @{ Name = "lan-router"; Kind = "icmp"; Host = "192.168.1.1" },
    @{ Name = "nucbox";     Kind = "icmp"; Host = "192.168.2.1" },
    @{ Name = "wan-cf";     Kind = "icmp"; Host = "1.1.1.1" },
    @{ Name = "wan-google"; Kind = "icmp"; Host = "8.8.8.8" }
)
if ($RoomRouter -ne "") {
    $targets += @{ Name = "room-router"; Kind = "icmp"; Host = $RoomRouter }
}

$riotIp = Resolve-IPv4 "data.riotgames.com"
if ($null -ne $riotIp) {
    $targets += @{ Name = "riot-cdn"; Kind = "tcp"; Host = $riotIp.ToString(); Port = 443 }
    Write-Host ("riot-cdn: data.riotgames.com -> " + $riotIp.ToString())
} else {
    Write-Warning "riot-cdn: не разрезолвился data.riotgames.com — цель пропущена"
}

$awsIp = Resolve-IPv4 "download.epicgames.com"
if ($null -ne $awsIp) {
    $targets += @{ Name = "aws-cdn"; Kind = "tcp"; Host = $awsIp.ToString(); Port = 443 }
    Write-Host ("aws-cdn: download.epicgames.com -> " + $awsIp.ToString())
} else {
    Write-Warning "aws-cdn: не разрезолвился download.epicgames.com — цель пропущена"
}

$ntpIp = Resolve-IPv4 "ptbtime1.ptb.de"
if ($null -ne $ntpIp) {
    $targets += @{ Name = "ntp-eu"; Kind = "ntp"; Host = $ntpIp.ToString() }
    Write-Host ("ntp-eu: ptbtime1.ptb.de -> " + $ntpIp.ToString())
} else {
    Write-Warning "ntp-eu: не разрезолвился ptbtime1.ptb.de — цель пропущена"
}

if (Get-Command Resolve-DnsName -ErrorAction SilentlyContinue) {
    $targets += @{ Name = "dns-eu"; Kind = "dns"; Host = "185.222.222.222" }
} else {
    Write-Warning "dns-eu: Resolve-DnsName недоступен — цель пропущена"
}

# --- probes ---
$ping = New-Object System.Net.NetworkInformation.Ping
$ntpPacket = New-Object byte[] 48
$ntpPacket[0] = 0x1B  # LI=0, VN=3, mode=3 (client)

function Probe-Icmp([string]$targetHost) {
    try {
        $reply = $ping.Send($targetHost, 1000)
        if ($reply.Status -eq [System.Net.NetworkInformation.IPStatus]::Success) {
            return @{ Ok = $true; Ms = [double]$reply.RoundtripTime; Info = "" }
        }
        return @{ Ok = $false; Ms = $null; Info = $reply.Status.ToString() }
    } catch {
        return @{ Ok = $false; Ms = $null; Info = "exception" }
    }
}

function Probe-Tcp([string]$targetHost, [int]$port) {
    $client = New-Object System.Net.Sockets.TcpClient
    try {
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        $ar = $client.BeginConnect($targetHost, $port, $null, $null)
        if ($ar.AsyncWaitHandle.WaitOne(1500) -and $client.Connected) {
            $sw.Stop()
            return @{ Ok = $true; Ms = $sw.Elapsed.TotalMilliseconds; Info = "" }
        }
        return @{ Ok = $false; Ms = $null; Info = "timeout" }
    } catch {
        return @{ Ok = $false; Ms = $null; Info = "exception" }
    } finally {
        $client.Close()
    }
}

function Probe-Ntp([string]$targetHost) {
    $udp = New-Object System.Net.Sockets.UdpClient
    $udp.Client.ReceiveTimeout = 1000
    try {
        $udp.Connect($targetHost, 123)
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        $udp.Send($ntpPacket, $ntpPacket.Length) | Out-Null
        $ep = New-Object System.Net.IPEndPoint ([System.Net.IPAddress]::Any, 0)
        $data = $udp.Receive([ref]$ep)
        $sw.Stop()
        if ($data.Length -ge 48) {
            return @{ Ok = $true; Ms = $sw.Elapsed.TotalMilliseconds; Info = "" }
        }
        return @{ Ok = $false; Ms = $null; Info = "short-reply" }
    } catch {
        return @{ Ok = $false; Ms = $null; Info = "timeout" }
    } finally {
        $udp.Close()
    }
}

function Probe-Dns([string]$server) {
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    try {
        Resolve-DnsName -Name "riotgames.com" -Type A -Server $server -DnsOnly -NoHostsFile -QuickTimeout | Out-Null
        $sw.Stop()
        return @{ Ok = $true; Ms = $sw.Elapsed.TotalMilliseconds; Info = "" }
    } catch {
        return @{ Ok = $false; Ms = $null; Info = "timeout" }
    }
}

# --- stats ---
$stats = @{}
foreach ($t in $targets) {
    $stats[$t.Name] = [pscustomobject]@{ Sent = 0; Lost = 0; SumMs = 0.0; MaxMs = 0.0; MaxStreak = 0; CurStreak = 0 }
}

$inv = [System.Globalization.CultureInfo]::InvariantCulture

function Write-Row($t, [bool]$ok, $ms, [string]$info) {
    $msText = ""
    if ($null -ne $ms) { $msText = [math]::Round($ms, 1).ToString($inv) }
    $line = "{0},{1},{2},{3},{4},{5}" -f (
        (Get-Date -Format "yyyy-MM-ddTHH:mm:ss.fffzzz"), $t.Name, $t.Kind,
        $(if ($ok) { "1" } else { "0" }), $msText, $info
    )
    Add-Content -Path $outPath -Value $line -Encoding ASCII

    $s = $stats[$t.Name]
    $s.Sent++
    if ($ok) {
        $s.CurStreak = 0
        $s.SumMs += $ms
        if ($ms -gt $s.MaxMs) { $s.MaxMs = $ms }
    } else {
        $s.Lost++
        $s.CurStreak++
        if ($s.CurStreak -gt $s.MaxStreak) { $s.MaxStreak = $s.CurStreak }
        Write-Host ("LOST " + $t.Name + " (" + $info + ")") -ForegroundColor Yellow
    }
}

Add-Content -Path $outPath -Value "time,target,kind,ok,ms,info" -Encoding ASCII
Write-Host ("writing " + $outPath)
Write-Host ("targets: " + (($targets | ForEach-Object { $_.Name }) -join ", "))
Write-Host "Ctrl+C чтобы остановить — CSV уже на диске"

$tick = 0
try {
    $deadline = (Get-Date).AddMinutes($Minutes)
    while ((Get-Date) -lt $deadline) {
        $tick++
        $tickStart = Get-Date
        foreach ($t in $targets) {
            switch ($t.Kind) {
                "icmp" { $r = Probe-Icmp $t.Host }
                "tcp"  { $r = Probe-Tcp $t.Host $t.Port }
                "ntp"  { $r = Probe-Ntp $t.Host }
                "dns"  { $r = Probe-Dns $t.Host }
                default { $r = @{ Ok = $false; Ms = $null; Info = "unknown-kind" } }
            }
            Write-Row $t $r.Ok $r.Ms $r.Info
        }
        if ($tick % 30 -eq 0) {
            $line = "tick " + $tick + ": "
            foreach ($t in $targets) {
                $s = $stats[$t.Name]
                $pct = 0
                if ($s.Sent -gt 0) { $pct = [math]::Round(100 * $s.Lost / $s.Sent) }
                $line += ($t.Name + " " + $pct + "% ")
            }
            Write-Host $line
        }
        $spent = ((Get-Date) - $tickStart).TotalMilliseconds
        $sleep = $IntervalSeconds * 1000 - $spent
        if ($sleep -gt 0) { Start-Sleep -Milliseconds $sleep }
    }
} finally {
    Write-Host ""
    Write-Host "=== summary ==="
    $rows = foreach ($t in $targets) {
        $s = $stats[$t.Name]
        $pct = 0.0
        if ($s.Sent -gt 0) { $pct = 100.0 * $s.Lost / $s.Sent }
        [pscustomobject]@{
            Target    = $t.Name
            Sent      = $s.Sent
            Lost      = $s.Lost
            LossPct   = [math]::Round($pct, 2)
            AvgMs     = $(if ($s.Sent - $s.Lost -gt 0) { [math]::Round($s.SumMs / ($s.Sent - $s.Lost), 1) } else { $null })
            MaxMs     = $(if ($s.MaxMs -gt 0) { [math]::Round($s.MaxMs, 1) } else { $null })
            MaxStreak = $s.MaxStreak
        }
    }
    $rows | Format-Table -AutoSize | Out-String | Write-Host
    Write-Host ("csv: " + $outPath)
}
