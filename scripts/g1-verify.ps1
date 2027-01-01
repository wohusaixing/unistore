# G1 real verification: GitHub Releases portable zip install + upgrade.
# Installs an older release of sharkdp/fd, verifies fd.exe --version, upgrades to
# the latest release, verifies the new version, then checks up-to-date/list.
$ErrorActionPreference = 'Stop'
$exe = Join-Path $PSScriptRoot '..\bin\unistore.exe'
if (-not (Test-Path $exe)) { throw "missing $exe" }
$installDir = Join-Path $env:LOCALAPPDATA 'Programs\fd'
if (Test-Path $installDir) { throw "install dir already exists: $installDir" }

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

$r = Invoke-UniStore -Arguments @('github-install', '--repo', 'sharkdp/fd', '--version', 'v10.2.0')
if ($r.ExitCode -ne 0) { throw ("github-install exit " + $r.ExitCode + ': ' + $r.StdErr) }
$inst = Read-Envelope $r.StdOut 'github-install'
if (-not $inst.ok) { throw ("github-install failed: " + $r.StdOut) }
$d = $inst.data
Write-Output ("INSTALL status={0} tag={1} asset={2} dir={3} files={4}" -f $d.status, $d.toTag, $d.asset, $d.installDir, $d.files)
if ($d.status -ne 'verified' -or $d.toTag -ne 'v10.2.0') { throw ("unexpected install result: " + ($d | ConvertTo-Json -Compress)) }
$fd = Join-Path $installDir 'fd.exe'
if (-not (Test-Path $fd)) { throw "fd.exe missing under $installDir" }
$v1 = (& $fd --version 2>&1 | Out-String).Trim()
Write-Output ("FD_AFTER_INSTALL=" + $v1)
if ($v1 -notmatch '10\.2\.0') { throw ("fd version after install mismatch: " + $v1) }

$u = Invoke-UniStore -Arguments @('github-upgrade', '--repo', 'sharkdp/fd')
if ($u.ExitCode -ne 0) { throw ("github-upgrade exit " + $u.ExitCode + ': ' + $u.StdErr) }
$up = Read-Envelope $u.StdOut 'github-upgrade'
if (-not $up.ok) { throw ("github-upgrade failed: " + $u.StdOut) }
$u2 = $up.data
Write-Output ("UPGRADE status={0} from={1} to={2} asset={3}" -f $u2.status, $u2.fromTag, $u2.toTag, $u2.asset)
if ($u2.status -ne 'verified' -or $u2.fromTag -ne 'v10.2.0') { throw ("unexpected upgrade result: " + ($u2 | ConvertTo-Json -Compress)) }
$v2 = (& $fd --version 2>&1 | Out-String).Trim()
Write-Output ("FD_AFTER_UPGRADE=" + $v2)
if ($v2 -notmatch [regex]::Escape(($u2.toTag -replace '^v', ''))) { throw ("fd version after upgrade mismatch: " + $v2) }

$a = Invoke-UniStore -Arguments @('github-upgrade', '--repo', 'sharkdp/fd')
$again = Read-Envelope $a.StdOut 'github-upgrade again'
if (-not $again.ok) { throw ("second github-upgrade failed: " + $a.StdOut) }
Write-Output ("UPGRADE_AGAIN status=" + $again.data.status)
if ($again.data.status -ne 'up-to-date') { throw ("second upgrade should be up-to-date: " + ($again.data | ConvertTo-Json -Compress)) }

$l = Invoke-UniStore -Arguments @('github-list')
$list = Read-Envelope $l.StdOut 'github-list'
if (-not $list.ok) { throw ("github-list failed: " + $l.StdOut) }
$count = @($list.data.installed).Count
Write-Output ("GITHUB_LIST count=" + $count + " tag=" + $list.data.installed[0].tag)
if ($count -lt 1 -or $list.data.installed[0].repo -ne 'sharkdp/fd') { throw ("github-list missing sharkdp/fd: " + $l.StdOut) }
Write-Output 'G1_VERIFY_OK'
