# Verify name-based source search and horizontal table scrolling with the e2e
# build under the safe winget guard (no install/uninstall/upgrade executed).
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

$port = 'tcp:127.0.0.1:47910'
Get-Process -Name 'unistore-e2e-softupd' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
# GitHub Search API is rate-limited for unauthenticated IPs; reuse the local
# gh CLI token for this child process only (never printed or written to disk).
if (-not $env:GITHUB_TOKEN) {
    $ghToken = (& gh auth token 2>$null | Select-Object -First 1)
    if ($ghToken) {
        $env:GITHUB_TOKEN = $ghToken.Trim()
        Write-Output 'GITHUB_TOKEN_SET_FOR_E2E=1'
    }
}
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
function WaitForPattern([string]$pattern, [int]$tries = 15) {
    for ($i = 0; $i -lt $tries; $i++) {
        Start-Sleep -Seconds 2
        $snap = Invoke-Auto @('snapshot', '-i')
        if ($snap -match $pattern) { return $snap }
    }
    return $snap
}

try {
    Start-Sleep -Seconds 5
    Write-Output (Invoke-Auto @('open', '--socket', $port)).Trim()
    $snap = ''
    for ($i = 0; $i -lt 20; $i++) {
        $snap = Invoke-Auto @('snapshot', '-i')
        if (@(Refs $snap 'row').Count -gt 0) { break }
        Start-Sleep -Seconds 2
    }
    Write-Output ("INSTALLED_ROWS=" + @(Refs $snap 'row').Count)
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '13-installed-horizontal-scroll.png')))

    $tabs = @(Refs $snap 'tab')
    if ($tabs.Count -lt 10) { Write-Output $snap; throw 'expected 10 tabs' }
    [void](Invoke-Auto @('press', $tabs[9], '--settle')) # 来源与安装
    $snap = Invoke-Auto @('snapshot', '-i')
    $searchField = RefByLine $snap 'textField' '输入软件名称，大小写不敏感'
    $searchBtn = RefByLine $snap 'button' '搜索'
    if (-not $searchField -or -not $searchBtn) { Write-Output $snap; throw 'name search controls missing' }

    # Winget search by name, lowercase input.
    [void](Invoke-Auto @('fill', $searchField, 'git', '--settle'))
    [void](Invoke-Auto @('press', $searchBtn, '--settle'))
    $snap = WaitForPattern '\[row\].*key=winget/'
    if ($snap -notmatch '\[row\].*key=winget/') { Write-Output $snap; throw 'winget name search produced no rows' }
    Write-Output 'WINGET_SEARCH_OK'
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '13-source-search-winget.png')))

    # Official search: case-insensitive PIX should match PixPin.
    $snap = Invoke-Auto @('snapshot', '-i')
    $officialRadio = RefByLine $snap 'radio' '官网源'
    if (-not $officialRadio) { Write-Output $snap; throw 'official source radio missing' }
    [void](Invoke-Auto @('press', $officialRadio, '--settle'))
    $snap = Invoke-Auto @('snapshot', '-i')
    $searchField = RefByLine $snap 'textField' '输入软件名称，大小写不敏感'
    [void](Invoke-Auto @('fill', $searchField, 'PIX', '--settle'))
    [void](Invoke-Auto @('press', (RefByLine $snap 'button' '搜索'), '--settle'))
    $snap = WaitForPattern 'key=official/pixpin'
    if ($snap -notmatch 'key=official/pixpin') { Write-Output $snap; throw 'official search PIX did not match pixpin' }
    Write-Output 'OFFICIAL_SEARCH_OK'
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '13-source-search-official.png')))

    # GitHub Releases search by name.
    $snap = Invoke-Auto @('snapshot', '-i')
    $githubRadio = RefByLine $snap 'radio' 'GitHub Releases'
    if (-not $githubRadio) { Write-Output $snap; throw 'github source radio missing' }
    [void](Invoke-Auto @('press', $githubRadio, '--settle'))
    $snap = Invoke-Auto @('snapshot', '-i')
    $searchField = RefByLine $snap 'textField' '输入软件名称，大小写不敏感'
    [void](Invoke-Auto @('fill', $searchField, 'fd', '--settle'))
    [void](Invoke-Auto @('press', (RefByLine $snap 'button' '搜索'), '--settle'))
    $snap = WaitForPattern '\[row\].*key=github/' 20
    if ($snap -notmatch '\[row\].*key=github/') {
        Write-Output $snap
        Write-Output '--- full snapshot search lines ---'
        $full = Invoke-Auto @('snapshot', '--full')
        $full -split "`n" | Where-Object { $_ -match '搜索|失败|找到|没有' } | Select-Object -First 15
        throw 'github name search produced no rows'
    }
    Write-Output 'GITHUB_SEARCH_OK'
    [void](Invoke-Auto @('screenshot', (Join-Path $shots '13-source-search-github.png')))

    $guard = if (Test-Path $guardLog) { Get-Content -Raw $guardLog } else { '' }
    if ($guard.Trim().Length -gt 0) {
        Write-Output '--- winget guard blocked mutating command(s) ---'
        Write-Output $guard
        throw 'e2e interaction attempted a mutating winget command; guard blocked it'
    }
    Write-Output ("GUARD_LOG_LEN=" + $guard.Length)
    Write-Output 'SEARCH_SCROLL_UI_OK'
}
finally {
    [void](Invoke-Auto @('close'))
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
}
