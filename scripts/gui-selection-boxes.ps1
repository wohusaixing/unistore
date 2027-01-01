# Verify the leading checkbox column and tri-state select-all header in the
# three batch tables, under the safe winget guard (no install/upgrade executed).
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

$port = 'tcp:127.0.0.1:47908'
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
    $snap = Invoke-Auto @('snapshot', '-i')
    $tabs = @(Refs $snap 'tab')
    if ($tabs.Count -lt 10) { Write-Output $snap; throw "expected 10 tabs, got $($tabs.Count)" }
    [void](Invoke-Auto @('press', $tabs[8], '--settle')) # 可升级软件

    $snap = Invoke-Auto @('snapshot', '-i')
    $check = RefByLine $snap 'button' '检查软件更新'
    if (-not $check) { Write-Output $snap; throw 'check updates button not found' }
    [void](Invoke-Auto @('press', $check, '--settle'))
    $rowButtons = @()
    for ($i = 0; $i -lt 18; $i++) {
        Start-Sleep -Seconds 2
        $snap = Invoke-Auto @('snapshot', '-i')
        $rowButtons = @(RowCheckboxRefs $snap)
        if ($rowButtons.Count -gt 0) { break }
    }
    $header = RefByLine $snap 'button' '全选或取消全选'
    Write-Output ("ROW_CHECKBOXES=" + $rowButtons.Count + " HEADER=" + $header)
    if ($rowButtons.Count -lt 1 -or -not $header) { Write-Output $snap; throw 'checkbox column or tri-state header missing' }

    $snap0 = Invoke-Auto @('snapshot', '-i')
    $sel0 = SelectedRows $snap0
    $visibleRows = @(Refs $snap0 'row').Count
    Write-Output ("INITIAL selected=$sel0 visibleRows=$visibleRows")
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '10-selection-unchecked.png')))

    [void](Invoke-Auto @('press', $header, '--settle'))
    Start-Sleep -Milliseconds 400
    $snap1 = Invoke-Auto @('snapshot', '-i')
    $sel1 = SelectedRows $snap1
    Write-Output ("SELECT_ALL selected=$sel1")
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '10-selection-all.png')))

    [void](Invoke-Auto @('press', $header, '--settle'))
    Start-Sleep -Milliseconds 400
    $snap2 = Invoke-Auto @('snapshot', '-i')
    $sel2 = SelectedRows $snap2
    Write-Output ("CLEAR_ALL selected=$sel2")
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '10-selection-cleared.png')))

    [void](Invoke-Auto @('press', $rowButtons[0], '--settle'))
    Start-Sleep -Milliseconds 400
    $snap3 = Invoke-Auto @('snapshot', '-i')
    $sel3 = SelectedRows $snap3
    Write-Output ("ONE_ROW selected=$sel3")
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '10-selection-mixed.png')))

    if ($sel0 -ne 0) { throw 'initial selection should be empty' }
    if ($visibleRows -lt 1 -or $sel1 -ne $visibleRows) { throw 'select-all did not check all visible rows' }
    if ($sel2 -ne 0) { throw 'second header click did not clear selection' }
    if ($sel3 -ne 1) { throw 'single row checkbox click did not select exactly one row' }

    # The other two batch tables must expose the same checkbox/header controls.
    $tabs = @(Refs (Invoke-Auto @('snapshot', '-i')) 'tab')
    [void](Invoke-Auto @('press', $tabs[1], '--settle')) # 升级与工具链
    $toolsSnap = Invoke-Auto @('snapshot', '-i')
    $toolsHeader = RefByLine $toolsSnap 'button' '全选或取消全选'
    $toolsRowButtons = @(Invoke-Auto @('snapshot', '-i') | Select-String -Pattern '\[button\] "选择 ' | Measure-Object).Count
    Write-Output ("TOOLCHAIN_HEADER=" + $toolsHeader + " TOOLCHAIN_ROW_BUTTONS=" + $toolsRowButtons)
    if (-not $toolsHeader -or $toolsRowButtons -lt 1) { Write-Output $toolsSnap; throw 'toolchain table checkbox controls missing' }

    $tabs = @(Refs (Invoke-Auto @('snapshot', '-i')) 'tab')
    [void](Invoke-Auto @('press', $tabs[0], '--settle')) # 软件管理
    $tabs = @(Refs (Invoke-Auto @('snapshot', '-i')) 'tab')
    [void](Invoke-Auto @('press', $tabs[9], '--settle')) # 来源与安装
    $srcSnap = Invoke-Auto @('snapshot', '-i')
    $ghHeader = RefByLine $srcSnap 'button' '全选或取消全选'
    $ghRowButtons = @(Invoke-Auto @('snapshot', '-i') | Select-String -Pattern '\[button\] "选择 ' | Measure-Object).Count
    Write-Output ("GITHUB_HEADER=" + $ghHeader + " GITHUB_ROW_BUTTONS=" + $ghRowButtons)
    if (-not $ghHeader -or $ghRowButtons -lt 1) { Write-Output $srcSnap; throw 'GitHub table checkbox controls missing' }
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '11-selection-github.png')))

    $guard = if (Test-Path $guardLog) { Get-Content -Raw $guardLog } else { '' }
    if ($guard.Trim().Length -gt 0) {
        Write-Output '--- winget guard blocked mutating command(s) ---'
        Write-Output $guard
        throw 'e2e interaction attempted a mutating winget command; guard blocked it'
    }
    Write-Output ("GUARD_LOG_LEN=" + $guard.Length)
    Write-Output 'SELECTION_BOXES_UI_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
