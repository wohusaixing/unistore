# Verify the installed-software table's checkbox column and tri-state header
# used for batch uninstall. Runs under the winget guard and never uninstalls.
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

$port = 'tcp:127.0.0.1:47909'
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
    $list = @(); foreach ($m in $ms) { $list += $m.Groups[1].Value }; return $list
}
function RefByLine([string]$text, [string]$role, [string]$labelPattern) {
    $pattern = '(?m)^\s*(@e\d+)\s+\[' + [regex]::Escape($role) + '\]\s+"' + $labelPattern + '"'
    $m = [regex]::Match($text, $pattern)
    if (-not $m.Success) { return $null }
    return $m.Groups[1].Value
}
function RowCheckboxRefs([string]$text) {
    return @(Refs $text 'button' | Where-Object { $text -match ('(?m)^\s*' + [regex]::Escape($_) + '\s+\[button\]\s+"选择 ') })
}
function SelectedRows([string]$text) {
    return ([regex]::Matches($text, '(?m)^\s*@e\d+\s+\[row\].*checked selected')).Count
}

try {
    Start-Sleep -Seconds 5
    Write-Output (Invoke-Auto @('open', '--socket', $port)).Trim()
    $snap = ''
    $rows = @()
    $rowButtons = @()
    for ($i = 0; $i -lt 20; $i++) {
        $snap = Invoke-Auto @('snapshot', '-i')
        $rows = @(Refs $snap 'row')
        $rowButtons = @(RowCheckboxRefs $snap)
        if ($rows.Count -gt 0 -and $rowButtons.Count -gt 0) { break }
        Start-Sleep -Seconds 2
    }
    $header = RefByLine $snap 'button' '全选或取消全选'
    $tabs = @(Refs $snap 'tab')
    Write-Output ("TABS=" + $tabs.Count + " ROWS=" + $rows.Count + " ROW_CHECKBOXES=" + $rowButtons.Count + " HEADER=" + $header)
    if ($tabs.Count -lt 10 -or $rows.Count -lt 1 -or $rowButtons.Count -lt 1 -or -not $header) {
        Write-Output $snap
        throw 'installed table checkbox column or header missing'
    }
    $initial = SelectedRows $snap
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '12-installed-uninstall-checkboxes.png')))

    [void](Invoke-Auto @('press', $header, '--settle'))
    Start-Sleep -Milliseconds 400
    $snapAll = Invoke-Auto @('snapshot', '-i')
    $all = SelectedRows $snapAll
    Write-Output ("INITIAL selected=$initial SELECT_ALL selected=$all visibleRows=" + $rows.Count)
    if ($initial -ne 0 -or $all -lt $rows.Count) { throw 'select-all did not mark all visible installed rows' }

    [void](Invoke-Auto @('press', $header, '--settle'))
    Start-Sleep -Milliseconds 400
    $snapClear = Invoke-Auto @('snapshot', '-i')
    $cleared = SelectedRows $snapClear
    if ($cleared -ne 0) { throw 'second header click did not clear installed selection' }

    $rowButtons = @(RowCheckboxRefs $snapClear)
    [void](Invoke-Auto @('press', $rowButtons[0], '--settle'))
    Start-Sleep -Milliseconds 400
    $snapOne = Invoke-Auto @('snapshot', '-i')
    $one = SelectedRows $snapOne
    Write-Output ("CLEAR selected=$cleared ONE_ROW selected=$one")
    if ($one -ne 1) { throw 'single installed-row checkbox click did not select exactly one row' }
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '12-installed-uninstall-selected.png')))

    $guard = if (Test-Path $guardLog) { Get-Content -Raw $guardLog } else { '' }
    if ($guard.Trim().Length -gt 0) {
        Write-Output '--- winget guard blocked mutating command(s) ---'
        Write-Output $guard
        throw 'e2e interaction attempted a mutating winget command; guard blocked it'
    }
    Write-Output ("GUARD_LOG_LEN=" + $guard.Length)
    Write-Output 'INSTALLED_SELECTION_UI_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
