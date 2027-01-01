# H2 GUI automation demo using the MyGo automation plugin + mygo-automation CLI.
# Launches the e2e build, drives the native UI (tabs, buttons, text field) via
# element refs from snapshots, and saves screenshots under docs\screenshots.
$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false) } catch {}
$root = Split-Path -Parent $PSScriptRoot
$auto = Join-Path $root 'bin\mygo-automation.exe'
$app = Join-Path $root 'bin\unistore-e2e.exe'
$shots = Join-Path $root 'docs\screenshots'
New-Item -ItemType Directory -Path $shots -Force | Out-Null
if (-not (Test-Path $auto)) { throw "missing $auto" }
if (-not (Test-Path $app)) { throw "missing $app" }

Get-Process -Name 'unistore-e2e' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
$env:MYGO_AUTOMATION = 'tcp:127.0.0.1:47899'
$proc = Start-Process -FilePath $app -PassThru
Set-Content -Path (Join-Path $env:TEMP 'unistore-e2e.pid') -Value $proc.Id -Encoding ASCII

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
    Write-Output (Invoke-Auto @('open', '--socket', 'tcp:127.0.0.1:47899')).Trim()

    $snap = Invoke-Auto @('snapshot', '-i')
    $tabs = @(Refs $snap 'tab')
    Write-Output ("TABS=" + ($tabs -join ','))
    if ($tabs.Count -lt 4) { throw 'expected at least 4 tabs in snapshot' }

    # 1) Toolchain tab + first screenshot
    [void](Invoke-Auto @('press', $tabs[1], '--settle'))
    $snap = Invoke-Auto @('snapshot', '-i')
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '02-toolchains.png')))
    $buttons = @(Refs $snap 'button')
    Write-Output ("TOOLCHAIN_BUTTONS=" + ($buttons -join ','))
    if ($buttons.Count -lt 1) { throw 'expected check-update button on toolchain tab' }

    # 2) Click "check toolchain updates" and wait for network results
    [void](Invoke-Auto @('press', $buttons[0], '--settle'))
    Start-Sleep -Seconds 14
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '03-toolchains-loaded.png')))

    # 3) Disk analysis tab: fill project dir, click Analyze, screenshot
    $snap = Invoke-Auto @('snapshot', '-i')
    $tabs = @(Refs $snap 'tab')
    [void](Invoke-Auto @('press', $tabs[3], '--settle'))
    $snap = Invoke-Auto @('snapshot', '-i')
    $fields = @(Refs $snap 'textField')
    $buttons = @(Refs $snap 'button')
    Write-Output ("DISK_FIELDS=" + ($fields -join ',') + " DISK_BUTTONS=" + ($buttons -join ','))
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '04-disk.png')))
    if ($fields.Count -lt 1 -or $buttons.Count -lt 1) { throw 'missing disk textField or Analyze button' }
    [void](Invoke-Auto @('fill', $fields[0], (Join-Path $root '.'), '--settle'))
    [void](Invoke-Auto @('press', $buttons[0], '--settle'))
    Start-Sleep -Seconds 12
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '05-disk-analysis.png')))

    # 4) Software tab screenshot (selection-ready state)
    $snap = Invoke-Auto @('snapshot', '-i')
    $tabs = @(Refs $snap 'tab')
    [void](Invoke-Auto @('press', $tabs[0], '--settle'))
    Start-Sleep -Milliseconds 600
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '01-software.png')))
    Write-Output 'H2_AUTOMATION_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
Get-ChildItem $shots | Select-Object Name, Length | Format-Table -AutoSize
