# G2 real verification: detect toolchains and upgrade pip or npm to a newer version.
$ErrorActionPreference = 'Stop'
$exe = Join-Path $PSScriptRoot '..\bin\unistore.exe'
if (-not (Test-Path $exe)) { throw "missing $exe" }

function Invoke-UniStore {
    param([string[]]$Arguments)
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $exe
    $psi.Arguments = ($Arguments -join ' ')
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.StandardOutputEncoding = [System.Text.UTF8Encoding]::new($false)
    $psi.StandardErrorEncoding = [System.Text.UTF8Encoding]::new($false)
    $psi.CreateNoWindow = $true
    $p = [System.Diagnostics.Process]::Start($psi)
    $out = $p.StandardOutput.ReadToEnd()
    $err = $p.StandardError.ReadToEnd()
    $p.WaitForExit()
    return [pscustomobject]@{ StdOut = $out; StdErr = $err; ExitCode = $p.ExitCode }
}

function Read-Envelope([string]$text, [string]$what) {
    try { return $text | ConvertFrom-Json } catch { throw ("$what returned invalid JSON: " + $text) }
}

$listRun = Invoke-UniStore -Arguments @('toolchain-list')
if ($listRun.ExitCode -ne 0) { throw ("toolchain-list exit " + $listRun.ExitCode + ': ' + $listRun.StdErr) }
$list = Read-Envelope $listRun.StdOut 'toolchain-list'
if (-not $list.ok) { throw ("toolchain-list failed: " + $listRun.StdOut) }
Write-Output ("TOOLCHAINS count=" + $list.data.count)
foreach ($t in $list.data.toolchains) {
    $extra = ''
    if ($t.checkError) { $extra = ' checkError=' + $t.checkError }
    Write-Output ("TOOL {0} installed={1} version={2} latest={3} update={4}{5}" -f $t.id, $t.installed, $t.version, $t.latest, $t.updateAvailable, $extra)
}

$targets = @('pip', 'npm')
$done = $false
foreach ($id in $targets) {
    $t = @($list.data.toolchains | Where-Object { $_.id -eq $id })[0]
    if (-not $t -or -not $t.installed) { Write-Output ("SKIP " + $id + " not installed"); continue }
    if (-not $t.updateAvailable) { Write-Output ("SKIP " + $id + " no update available (version=" + $t.version + " latest=" + $t.latest + ")"); continue }
    $r = Invoke-UniStore -Arguments @('toolchain-upgrade', '--id', $id)
    if ($r.ExitCode -ne 0) { throw ("toolchain-upgrade exit " + $r.ExitCode + ': ' + $r.StdErr) }
    $envl = Read-Envelope $r.StdOut ('toolchain-upgrade ' + $id)
    if (-not $envl.ok) { throw ("toolchain-upgrade failed: " + $r.StdOut) }
    $d = $envl.data
    Write-Output ("UPGRADE {0} status={1} from={2} to={3} cmd={4}" -f $d.id, $d.status, $d.fromVersion, $d.toVersion, $d.command)
    if ($d.status -eq 'verified' -and $d.fromVersion -ne $d.toVersion) { $done = $true; break }
    if ($d.status -ne 'up-to-date') { Write-Output ("UPGRADE_MESSAGE " + $d.message) }
}
if (-not $done) { throw 'no toolchain was upgraded to a new version' }
Write-Output 'G2_VERIFY_OK'
