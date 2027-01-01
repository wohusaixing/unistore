# 一次性安装 UniStorePrivileged 管理员服务。
# 必须以管理员身份运行；需要用户明确同意后执行。
$ErrorActionPreference = 'Stop'
$logDir = Join-Path $env:ProgramData 'BC-UniStore'
New-Item -ItemType Directory -Force -Path $logDir | Out-Null
$log = Join-Path $logDir 'install-service.log'
"START $(Get-Date -Format o)" | Set-Content -Path $log -Encoding UTF8

try {
    $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'not elevated'
    }
    Add-Content -Path $log -Value 'elevated=yes'

    # Release zip layout: unistore.exe next to scripts\; dev layout: ..\bin\unistore.exe.
    $exe = Join-Path $PSScriptRoot '..\unistore.exe'
    if (-not (Test-Path $exe)) {
        $exe = Join-Path $PSScriptRoot '..\bin\unistore.exe'
    }
    if (-not (Test-Path $exe)) {
        throw "missing unistore.exe: checked ..\unistore.exe (release layout) and ..\bin\unistore.exe (dev layout)"
    }
    $exe = (Resolve-Path $exe).Path
    $binPath = '"' + $exe + '" service run'
    Add-Content -Path $log -Value "binPath=$binPath"

    $dataDir = Join-Path $env:ProgramData 'BC-UniStore\service'
    New-Item -ItemType Directory -Force -Path $dataDir | Out-Null
    & icacls.exe $dataDir /inheritance:r /grant:r 'SYSTEM:(OI)(CI)F' 'Administrators:(OI)(CI)F' 2>&1 | Add-Content -Path $log
    if ($LASTEXITCODE -ne 0) { throw 'icacls failed' }
    Add-Content -Path $log -Value 'acl=ok'

    & sc.exe query UniStorePrivileged 2>&1 | Out-Null
    if ($LASTEXITCODE -eq 0) {
        & sc.exe stop UniStorePrivileged 2>&1 | Add-Content -Path $log
        Start-Sleep -Seconds 1
        & sc.exe delete UniStorePrivileged 2>&1 | Add-Content -Path $log
        Start-Sleep -Seconds 1
    }

    & sc.exe create UniStorePrivileged binPath= $binPath start= auto DisplayName= 'UniStore Privileged Service' 2>&1 | Add-Content -Path $log
    if ($LASTEXITCODE -ne 0) { throw "sc create failed: $LASTEXITCODE" }
    & sc.exe description UniStorePrivileged 'UniStore privileged service' 2>&1 | Add-Content -Path $log
    & sc.exe failure UniStorePrivileged reset= 86400 actions= restart/5000 2>&1 | Add-Content -Path $log
    & sc.exe start UniStorePrivileged 2>&1 | Add-Content -Path $log
    $startCode = $LASTEXITCODE
    Start-Sleep -Seconds 2
    & sc.exe query UniStorePrivileged 2>&1 | Add-Content -Path $log
    Add-Content -Path $log -Value "startExit=$startCode"
    Add-Content -Path $log -Value 'OK'
} catch {
    Add-Content -Path $log -Value ('ERROR: ' + ($_ | Out-String))
    exit 1
}
