# 停止并删除 UniStorePrivileged 服务（管理员）。
# 默认保留 %ProgramData%\BC-UniStore\service 中的备份/扫描数据。
$ErrorActionPreference = 'Stop'

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw '请右键以管理员身份运行此脚本。'
}

& sc.exe stop UniStorePrivileged | Out-Null
Start-Sleep -Seconds 1
& sc.exe delete UniStorePrivileged | Out-Null
Write-Host 'UniStorePrivileged 已停止并删除；备份数据保留在 %ProgramData%\BC-UniStore\service。'
