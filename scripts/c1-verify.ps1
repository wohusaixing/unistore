# C1 real verification: portable app uninstall + automatic residual cleanup.
# Creates a controlled residual (named after the app) before uninstalling, then
# verifies the UniStore uninstall flow removed the app and the residual in the
# same call, with a registry backup available for restore.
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

function Read-Json([string]$text, [string]$what) {
    try {
        return $text | ConvertFrom-Json
    } catch {
        throw ("$what returned invalid JSON: " + $text)
    }
}

$inventoryRun = Invoke-UniStore -Arguments @('inventory')
$inventory = Read-Json $inventoryRun.StdOut 'inventory'
if (-not $inventory.ok) { throw ("inventory failed: " + $inventoryRun.StdOut + ' ' + $inventoryRun.StdErr) }
$apps = @($inventory.data.apps | Where-Object { $_.name -eq 'RipGrep MSVC' })
if ($apps.Count -eq 0) { throw 'RipGrep MSVC is not installed; run: bin\unistore.exe install --id BurntSushi.ripgrep.MSVC --source winget' }
$app = $apps[0]
Write-Output ("APP_ID=" + $app.id)
Write-Output ("SCOPE=" + $app.scope + " ARCH=" + $app.architecture)
Write-Output ("INSTALL=" + $app.installLocation)

$residDir = Join-Path $env:LOCALAPPDATA 'RipGrep MSVC'
New-Item -ItemType Directory -Path $residDir -Force | Out-Null
Set-Content -Path (Join-Path $residDir 'residual-test.txt') -Value 'unistore residual fixture' -Encoding UTF8
New-Item -Path 'HKCU:\Software\RipGrep MSVC' -Force | Out-Null
New-ItemProperty -Path 'HKCU:\Software\RipGrep MSVC' -Name 'Fixture' -Value 'unistore' -PropertyType String -Force | Out-Null
$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
New-ItemProperty -Path $runKey -Name 'RipGrep MSVC' -Value (Join-Path $app.installLocation 'rg.exe') -PropertyType String -Force | Out-Null
Write-Output 'FIXTURE_READY'

$uninstallRun = Invoke-UniStore -Arguments @('uninstall', '--app-id', $app.id)
$raw = $uninstallRun.StdOut
$resultPath = Join-Path $env:TEMP 'unistore-c1-uninstall.json'
Set-Content -Path $resultPath -Value $raw -Encoding UTF8
Write-Output $raw
if ($uninstallRun.ExitCode -ne 0) { throw ("uninstall exit " + $uninstallRun.ExitCode + ': ' + $uninstallRun.StdErr) }
$result = Read-Json $raw 'uninstall'
if (-not $result.ok) { throw ("uninstall failed: " + $raw) }

$outcome = @($result.data.outcomes)[0]
if (-not $outcome) { throw 'no uninstall outcome' }
if ($outcome.uninstall.status -ne 'verified') { throw ("uninstall not verified: " + $outcome.uninstall.status + ' ' + $outcome.uninstall.message) }
if (-not $outcome.residual) { throw 'no residual scan result; auto cleanup did not run' }
$res = $outcome.residual
Write-Output ("RESIDUAL scanned={0} cleaned={1} skipped={2} failed={3}" -f $res.scanned, $res.cleaned, $res.skipped, $res.failed)
if ($res.failed -ne 0) { throw ("residual cleanup had failures: " + ($res.items | ConvertTo-Json -Compress)) }

# Verify the controlled fixtures are gone.
if (Test-Path $residDir) { throw "residual directory still exists: $residDir" }
if (Test-Path 'HKCU:\Software\RipGrep MSVC') { throw 'HKCU residual key still exists' }
$runValue = (Get-ItemProperty -Path $runKey -Name 'RipGrep MSVC' -ErrorAction SilentlyContinue)
if ($null -ne $runValue) { throw 'HKCU Run residual value still exists' }

# The application itself must be gone from UniStore inventory.
$afterRun = Invoke-UniStore -Arguments @('inventory')
$after = Read-Json $afterRun.StdOut 'inventory after uninstall'
if (@($after.data.apps | Where-Object { $_.name -eq 'RipGrep MSVC' }).Count -ne 0) { throw 'RipGrep MSVC still in inventory' }

# Collect the registry backups created by this flow, proving deletion is restorable.
$backupRun = Invoke-UniStore -Arguments @('registry-backups')
$backups = Read-Json $backupRun.StdOut 'registry-backups'
$backupCount = @($backups.data.backups).Count
Write-Output ("REGISTRY_BACKUPS=" + $backupCount)
if ($backupCount -lt 1) { throw 'expected at least one registry backup' }
Write-Output 'C1_VERIFY_OK'
