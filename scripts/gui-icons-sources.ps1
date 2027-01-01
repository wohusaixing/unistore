# Verify the installed-software icons/sources UI and the Sources & Install tab
# with the e2e build under the safe winget guard (no install/upgrade executed).
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
$root = Split-Path -Parent $PSScriptRoot
$auto = Join-Path $root 'bin\mygo-automation.exe'
$app = Join-Path $root 'bin\unistore-e2e-softupd.exe'
$shots = Join-Path $root 'docs\screenshots'
$guardDir = Join-Path $root 'bin\e2e-winget-guard'
$guardExe = Join-Path $guardDir 'winget.exe'
$guardLog = Join-Path ([IO.Path]::GetTempPath()) 'unistore-e2e-winget-guard.log'
New-Item -ItemType Directory -Path $shots -Force | Out-Null
New-Item -ItemType Directory -Path $guardDir -Force | Out-Null
if (-not (Test-Path $auto)) { throw "missing $auto" }
if (-not (Test-Path $app)) { throw "missing $app" }
if (-not (Test-Path $guardExe)) {
    & go -C $root build -o $guardExe .\scripts\e2e-winget-guard
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path $guardExe)) { throw 'failed to build e2e winget guard' }
}
Remove-Item -LiteralPath $guardLog -Force -ErrorAction SilentlyContinue

$port = 'tcp:127.0.0.1:47906'
Get-Process -Name 'unistore-e2e-softupd' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
$env:MYGO_AUTOMATION = $port
$env:UNISTORE_E2E_WINGET_GUARD_LOG = $guardLog
$env:PATH = "$guardDir;$env:PATH"
$proc = Start-Process -FilePath $app -PassThru

function Invoke-Auto {
    param([string[]]$Arguments)
    $out = & $auto @Arguments 2>&1 | Out-String
    if ($LASTEXITCODE -ne 0) { Write-Output ("AUTO_ERR(" + ($Arguments -join ' ') + "): " + $out) }
    return $out
}
function Refs([string]$text, [string]$role) {
    $ms = [regex]::Matches($text, '(?m)^\s*(@e\d+)\s+\[' + [regex]::Escape($role) + '\]')
    $list = @()
    foreach ($m in $ms) { $list += $m.Groups[1].Value }
    return $list
}

try {
    Start-Sleep -Seconds 5
    Write-Output (Invoke-Auto @('open', '--socket', $port)).Trim()
    $snap = ''
    $rows = @()
    for ($i = 0; $i -lt 18; $i++) {
        $snap = Invoke-Auto @('snapshot', '-i')
        $rows = @(Refs $snap 'row')
        if ($rows.Count -gt 0) { break }
        Start-Sleep -Seconds 2
    }
    $tabs = @(Refs $snap 'tab')
    Write-Output ("TABS=" + $tabs.Count + " ROWS=" + $rows.Count)
    if ($tabs.Count -lt 10) {
        Write-Output '--- installed snapshot ---'
        Write-Output $snap
        throw "expected 10 tabs (7 top + 3 software sub-tabs), got $($tabs.Count)"
    }
    if ($rows.Count -lt 1) {
        Write-Output '--- installed snapshot ---'
        Write-Output $snap
        throw 'installed software rows did not load'
    }
    $shot1 = Join-Path $shots '08-installed-apps-icons-sources.png'
    [void](Invoke-Auto @('screenshot', $shot1))

    # Exercise the source filter (radios are the source filter segments here).
    $radios = @(Refs $snap 'radio')
    Write-Output ("SOURCE_FILTER_RADIOS=" + $radios.Count)
    if ($radios.Count -ge 6) {
        [void](Invoke-Auto @('press', $radios[2], '--settle')) # GitHub
        $filtered = Invoke-Auto @('snapshot', '-i')
        $ghRows = @(Refs $filtered 'row')
        Write-Output ("ROWS_FILTERED_GITHUB=" + $ghRows.Count)
        [void](Invoke-Auto @('screenshot', (Join-Path $shots '08-installed-apps-filter-github.png')))
        [void](Invoke-Auto @('press', $radios[0], '--settle')) # All
    }

    # Switch to the third software sub-tab: Sources & Install.
    $snap = Invoke-Auto @('snapshot', '-i')
    $tabs = @(Refs $snap 'tab')
    [void](Invoke-Auto @('press', $tabs[9], '--settle'))
    $srcSnap = Invoke-Auto @('snapshot', '-i')
    $srcRows = @(Refs $srcSnap 'row')
    $srcButtons = @(Refs $srcSnap 'button')
    Write-Output ("SOURCES_ROWS=" + $srcRows.Count + " SOURCES_BUTTONS=" + $srcButtons.Count)
    if ($srcRows.Count -lt 1 -or $srcButtons.Count -lt 4) {
        Write-Output '--- sources snapshot ---'
        Write-Output $srcSnap
        throw 'sources/install tab did not render rows and action buttons'
    }
    $shot2 = Join-Path $shots '09-sources-install.png'
    [void](Invoke-Auto @('screenshot', $shot2))

    $guard = if (Test-Path $guardLog) { Get-Content -Raw $guardLog } else { '' }
    if ($guard.Trim().Length -gt 0) {
        Write-Output '--- winget guard blocked mutating command(s) ---'
        Write-Output $guard
        throw 'e2e interaction attempted a mutating winget command; guard blocked it'
    }
    Write-Output ("GUARD_LOG_LEN=" + $guard.Length)
    Write-Output 'ICONS_SOURCES_UI_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
Get-ChildItem $shots | Where-Object { $_.Name -like '08-*.png' -or $_.Name -like '09-*.png' } | Select-Object Name, Length
