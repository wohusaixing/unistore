# Verify the software update page (check updates, multi-select list) with the
# e2e build. Uses a separate binary/port and a guard winget wrapper: read-only
# winget calls reach real winget; any install/uninstall/upgrade --id is blocked
# and logged, so this verification never changes installed software.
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

$port = 'tcp:127.0.0.1:47903'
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
    $snap = Invoke-Auto @('snapshot', '-i')
    $tabs = @(Refs $snap 'tab')
    # 7 top-level tabs, then 3 software sub-tabs: [7] installed, [8] upgradable, [9] sources.
    if ($tabs.Count -lt 10) {
        Write-Output '--- initial snapshot ---'
        Write-Output $snap
        throw "expected at least 10 tabs (top + software sub-tabs), got $($tabs.Count)"
    }
    [void](Invoke-Auto @('press', $tabs[8], '--settle'))

    $snap = Invoke-Auto @('snapshot', '-i')
    $buttons = @(Refs $snap 'button')
    if ($buttons.Count -lt 4) {
        Write-Output '--- software updates snapshot ---'
        Write-Output $snap
        throw "software update action buttons missing (got $($buttons.Count))"
    }
    [void](Invoke-Auto @('press', $buttons[0], '--settle'))
    Start-Sleep -Seconds 15

    $snap = Invoke-Auto @('snapshot', '-i')
    if ($snap -notmatch '检查完成') {
        Start-Sleep -Seconds 15
        $snap = Invoke-Auto @('snapshot', '-i')
    }
    if ($snap -notmatch '检查完成') {
        Write-Output '--- snapshot after check ---'
        Write-Output $snap
        throw 'software update check did not finish'
    }
    $rows = @(Refs $snap 'row')
    Write-Output ("UPGRADE_ROWS_VISIBLE=" + $rows.Count)
    if ($rows.Count -lt 1) { throw 'no upgradable rows shown' }
    $shot1 = Join-Path $shots '07-software-updates.png'
    [void](Invoke-Auto @('screenshot', $shot1))

    # Select all; snapshot -i omits static progress text, so assert row state.
    $buttons = @(Refs $snap 'button')
    if ($buttons.Count -lt 4) { throw "action buttons missing after check (got $($buttons.Count))" }
    [void](Invoke-Auto @('press', $buttons[1], '--settle'))
    $snap2 = Invoke-Auto @('snapshot', '-i')
    $selected = @([regex]::Matches($snap2, '(?m)^\s*(@e\d+)\s+\[row\].*checked selected'))
    Write-Output ("SELECTED_ROWS_VISIBLE=" + $selected.Count)
    if ($selected.Count -lt 1) {
        Write-Output '--- snapshot after select-all ---'
        Write-Output $snap2
        throw 'select-all did not mark rows as checked selected'
    }
    $shot2 = Join-Path $shots '07-software-updates-selected.png'
    [void](Invoke-Auto @('screenshot', $shot2))

    $guard = if (Test-Path $guardLog) { Get-Content -Raw $guardLog } else { '' }
    if ($guard.Trim().Length -gt 0) {
        Write-Output '--- winget guard blocked mutating command(s) ---'
        Write-Output $guard
        throw 'e2e interaction attempted a mutating winget command; guard blocked it'
    }
    Write-Output ("GUARD_LOG_LEN=" + $guard.Length)
    Write-Output 'SOFTWARE_UPDATES_UI_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
Get-ChildItem $shots | Where-Object { $_.Name -like '07-*.png' } | Select-Object Name, Length
