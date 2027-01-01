# H4 real verification: duplicate and empty-file/dir scanning + cleanup, plus
# Recycle Bin dry-run, on a temporary fixture directory.
$ErrorActionPreference = 'Stop'
$exe = Join-Path $PSScriptRoot '..\bin\unistore.exe'
if (-not (Test-Path $exe)) { throw "missing $exe" }
$root = Join-Path $env:TEMP ('unistore-h4-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root -Force | Out-Null
try {
    $keep = Join-Path $root 'keep.txt'
    $copy = Join-Path $root 'copy.txt'
    $unique = Join-Path $root 'unique.txt'
    $emptyDir = Join-Path $root 'empty-dir'
    $zero = Join-Path $root 'zero.txt'
    Set-Content -Path $keep -Value 'same-content-123' -Encoding UTF8 -NoNewline
    Set-Content -Path $copy -Value 'same-content-123' -Encoding UTF8 -NoNewline
    Set-Content -Path $unique -Value 'unique-content' -Encoding UTF8 -NoNewline
    New-Item -ItemType Directory -Path $emptyDir -Force | Out-Null
    New-Item -ItemType File -Path $zero -Force | Out-Null

    function Invoke-UniStore {
        param([string[]]$Arguments)
        $psi = New-Object System.Diagnostics.ProcessStartInfo
        $psi.FileName = $exe
        $psi.Arguments = ($Arguments -join ' ')
        $psi.UseShellExecute = $false
        $psi.RedirectStandardOutput = $true
        $psi.RedirectStandardError = $true
        $psi.StandardOutputEncoding = [System.Text.UTF8Encoding]::new($false)
        $psi.StandardErrorEncoding = [System.Text.UTF8Encoding]::new($false)
        $psi.CreateNoWindow = $true
        $p = [System.Diagnostics.Process]::Start($psi)
        $out = $p.StandardOutput.ReadToEnd()
        $err = $p.StandardError.ReadToEnd()
        $p.WaitForExit()
        return [pscustomobject]@{ StdOut = $out; StdErr = $err; ExitCode = $p.ExitCode }
    }
    function Read-Envelope([string]$text, [string]$what) {
        try { return $text | ConvertFrom-Json } catch { throw ("$what invalid JSON: " + $text) }
    }

    $scanRun = Invoke-UniStore -Arguments @('duplicates-scan', '--root', $root, '--min-size', '1')
    if ($scanRun.ExitCode -ne 0) { throw ("duplicates-scan exit " + $scanRun.ExitCode + ': ' + $scanRun.StdErr) }
    $scan = Read-Envelope $scanRun.StdOut 'duplicates-scan'
    if (-not $scan.ok) { throw ("duplicates-scan failed: " + $scanRun.StdOut) }
    $groups = @($scan.data.groups)
    Write-Output ("DUPLICATES groups=" + $groups.Count + " wasted=" + $scan.data.wastedBytes)
    if ($groups.Count -lt 1) { throw 'expected at least one duplicate group' }
    $group = $groups[0]
    $keptFile = $group.files[0].path
    $deletedFile = $group.files[1].path

    $cleanRun = Invoke-UniStore -Arguments @('duplicates-clean', '--scan', $scan.data.scanId, '--group', $group.id, '--mode', 'permanent')
    $clean = Read-Envelope $cleanRun.StdOut 'duplicates-clean'
    if (-not $clean.ok -or $clean.data.succeeded -lt 1) { throw ("duplicates-clean failed: " + $cleanRun.StdOut) }
    Write-Output ("DUPLICATES_CLEAN succeeded=" + $clean.data.succeeded + " freed=" + $clean.data.freedBytes)
    if (-not (Test-Path -LiteralPath $keptFile)) { throw ("kept file missing: " + $keptFile) }
    if (Test-Path -LiteralPath $deletedFile) { throw ("duplicate still exists: " + $deletedFile) }

    $emptyRun = Invoke-UniStore -Arguments @('empty-scan', '--root', $root)
    $empty = Read-Envelope $emptyRun.StdOut 'empty-scan'
    if (-not $empty.ok -or $empty.data.entryCount -lt 2) { throw ("empty-scan expected empty dir + zero file: " + $emptyRun.StdOut) }
    Write-Output ("EMPTY entries=" + $empty.data.entryCount)
    $emptyCleanRun = Invoke-UniStore -Arguments @('empty-clean', '--scan', $empty.data.scanId, '--mode', 'permanent')
    $emptyClean = Read-Envelope $emptyCleanRun.StdOut 'empty-clean'
    if (-not $emptyClean.ok -or $emptyClean.data.succeeded -ne $empty.data.entryCount) { throw ("empty-clean failed: " + $emptyCleanRun.StdOut) }
    if (Test-Path -LiteralPath $emptyDir) { throw ("empty dir still exists: " + $emptyDir) }
    if (Test-Path -LiteralPath $zero) { throw ("zero file still exists: " + $zero) }
    Write-Output ("EMPTY_CLEAN succeeded=" + $emptyClean.data.succeeded)

    $recycleRun = Invoke-UniStore -Arguments @('recycle-empty', '--dry-run')
    $recycle = Read-Envelope $recycleRun.StdOut 'recycle-empty'
    if (-not $recycle.ok -or $recycle.data.status -ne 'planned') { throw ("recycle-empty dry-run failed: " + $recycleRun.StdOut) }
    Write-Output 'H4_VERIFY_OK'
}
finally {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
