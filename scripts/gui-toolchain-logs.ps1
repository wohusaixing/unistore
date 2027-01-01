# Verify the new toolchain progress + log UI using the e2e build. The user's
# running release GUI is not touched; this uses a separate binary and port.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$auto = Join-Path $root 'bin\mygo-automation.exe'
$app = Join-Path $root 'bin\unistore-e2e-new.exe'
$shots = Join-Path $root 'docs\screenshots'
New-Item -ItemType Directory -Path $shots -Force | Out-Null
if (-not (Test-Path $auto)) { throw "missing $auto" }
if (-not (Test-Path $app)) { throw "missing $app" }

Get-Process -Name 'unistore-e2e-new' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
$env:MYGO_AUTOMATION = 'tcp:127.0.0.1:47901'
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
    Write-Output (Invoke-Auto @('open', '--socket', 'tcp:127.0.0.1:47901')).Trim()
    $snap = Invoke-Auto @('snapshot', '-i')
    $tabs = @(Refs $snap 'tab')
    if ($tabs.Count -lt 2) { throw 'toolchain tab missing' }
    [void](Invoke-Auto @('press', $tabs[1], '--settle'))
    $snap = Invoke-Auto @('snapshot', '-i')
    $buttons = @(Refs $snap 'button')
    if ($buttons.Count -lt 1) { throw 'check-update button missing' }
    [void](Invoke-Auto @('press', $buttons[0], '--settle'))
    Start-Sleep -Seconds 16
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '06-toolchain-progress-log.png')))
    $snap = Invoke-Auto @('snapshot', '-i')
    Write-Output '--- progress/log snapshot (filtered) ---'
    $snap -split "`n" | Where-Object { $_ -match '检查|升级|日志|完成后|正在|@e1[0-9][0-9]' } | Select-Object -First 30
    Write-Output 'TOOLCHAIN_LOGS_UI_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
Get-ChildItem $shots | Where-Object { $_.Name -like '06-*' } | Select-Object Name,Length
