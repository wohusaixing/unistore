# Verify the Settings & Configuration center with the e2e build under the
# winget guard. Only read-only status checks are clicked; no install/uninstall
# or UAC-triggering service action is executed.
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

$port = 'tcp:127.0.0.1:47911'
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
function RefByLine([string]$text, [string]$role, [string]$labelPattern) {
    $pattern = '(?m)^\s*(@e\d+)\s+\[' + [regex]::Escape($role) + '\]\s+"' + $labelPattern + '"'
    $m = [regex]::Match($text, $pattern)
    if (-not $m.Success) { return $null }
    return $m.Groups[1].Value
}

try {
    Start-Sleep -Seconds 5
    Write-Output (Invoke-Auto @('open', '--socket', $port)).Trim()
    $snap = Invoke-Auto @('snapshot', '-i')
    $settingsTab = RefByLine $snap 'tab' '设置与配置'
    if (-not $settingsTab) { Write-Output $snap; throw 'settings tab missing' }
    [void](Invoke-Auto @('press', $settingsTab, '--settle'))
    $snap = Invoke-Auto @('snapshot', '-i')

    $required = @(
        '打开数据目录', '打开备份目录', '显示规则配置文件', '从磁盘读取', '保存并重载',
        '恢复默认（清空自定义）', '打开官网源目录', '打开规则与审计', '重新加载规则',
        '检查服务状态', '安装并启动服务（管理员）', '卸载服务（管理员）', '打开服务数据目录'
    )
    $missing = @()
    foreach ($label in $required) {
        if (-not (RefByLine $snap 'button' ([regex]::Escape($label)))) { $missing += $label }
    }
    Write-Output ("SETTINGS_BUTTONS_FOUND=" + ($required.Count - $missing.Count) + "/" + $required.Count)
    if ($missing.Count -gt 0) { Write-Output ("MISSING=" + ($missing -join ',')); Write-Output $snap; throw 'settings buttons missing' }

    $full = Invoke-Auto @('snapshot', '--full')
    foreach ($needle in @('数据与配置目录', 'BC-UniStore 是早期历史兼容目录名', 'official-sites.json', '管理员服务（可选）', 'LocalSystem', 'Windows UAC')) {
        if (-not $full.Contains($needle)) { Write-Output $full; throw "settings explanation text missing: $needle" }
    }
    Write-Output 'SETTINGS_EXPLANATION_TEXT_OK'
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '14-settings-center.png')))

    $checkBtn = RefByLine $snap 'button' '检查服务状态'
    [void](Invoke-Auto @('press', $checkBtn, '--settle'))
    $statusLine = ''
    for ($i = 0; $i -lt 10; $i++) {
        Start-Sleep -Seconds 1
        $full = Invoke-Auto @('snapshot', '--full')
        $m = [regex]::Match($full, '(?m)^\s*@e\d+\s+\[text\]\s+"(服务状态：[^"]+)"')
        if ($m.Success -and $m.Groups[1].Value -notmatch '尚未检查') { $statusLine = $m.Groups[1].Value; break }
    }
    if (-not $statusLine) { Write-Output $full; throw 'service status text did not update' }
    Write-Output ("SERVICE_STATUS_LINE=" + $statusLine)
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '14-settings-center-service.png')))

    $guard = if (Test-Path $guardLog) { Get-Content -Raw $guardLog } else { '' }
    if ($guard.Trim().Length -gt 0) {
        Write-Output '--- winget guard blocked mutating command(s) ---'
        Write-Output $guard
        throw 'e2e interaction attempted a mutating winget command; guard blocked it'
    }
    Write-Output ("GUARD_LOG_LEN=" + $guard.Length)
    Write-Output 'SETTINGS_CENTER_UI_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
