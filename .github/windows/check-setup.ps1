[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Setup,
    [Parameter(Mandatory)][string]$Work,
    [switch]$Iroh
)
Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true') { throw 'check-setup: this installs into the real profile; it runs only in CI' }

$app = Join-Path $Work 'app'
$bin = Join-Path $app 'bin'
$programs = [Environment]::GetFolderPath('Programs')
$lnk = Join-Path $programs 'Hand.lnk'
$deskLnk = Join-Path ([Environment]::GetFolderPath('Desktop')) 'Hand.lnk'
$description = 'Hand, the supervisor window for your agent fleets'
$foreign = "$description (custom)"
$icon = Join-Path $PSScriptRoot '..\..\packaging\windows\hand.ico'
$secondhand = Join-Path $env:USERPROFILE '.secondhand'
$drafts = Join-Path $env:LOCALAPPDATA 'hand-desktop\drafts'
$fleet = Join-Path $Work 'fleet'
$hadSecondhand = Test-Path -LiteralPath $secondhand
$keep = @(
    (Join-Path $secondhand 'setup-check\keep.txt'),
    (Join-Path $drafts 'setup-check.txt'),
    (Join-Path $fleet 'hand.db')
)
$uninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{3BB75498-076C-47AD-916A-C35EDB756592}_is1'

function Fail([string]$Message) { throw "check-setup: $Message" }
function Expect([bool]$Condition, [string]$Message) { if (-not $Condition) { Fail $Message } }

function Get-UserPath {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
    try { return [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames) }
    finally { $key.Close() }
}
function Get-PathCount { @((Get-UserPath).Split(';', [StringSplitOptions]::RemoveEmptyEntries) | Where-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') -eq $bin }).Count }
function Get-LiteralCount { @((Get-UserPath).Split(';', [StringSplitOptions]::RemoveEmptyEntries) | Where-Object { $_.TrimEnd('\') -eq $bin }).Count }
function Add-UserPath([string]$Entry) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    try {
        $old = Get-UserPath
        $key.SetValue('Path', $(if ($old) { "$old;$Entry" } else { $Entry }), [Microsoft.Win32.RegistryValueKind]::ExpandString)
    }
    finally { $key.Close() }
}
function Test-UninstallKey {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($uninstallKey)
    if ($key) { $key.Close() }
    return [bool]$key
}
function Read-Link([string]$Path) {
    $l = (New-Object -ComObject WScript.Shell).CreateShortcut($Path)
    return @{ Target = $l.TargetPath; Dir = $l.WorkingDirectory; Icon = $l.IconLocation; Description = $l.Description }
}
function Write-Link([string]$Path, [string]$Text) {
    $l = (New-Object -ComObject WScript.Shell).CreateShortcut($Path)
    $l.TargetPath = (Join-Path $env:SystemRoot 'System32\notepad.exe')
    $l.Description = $Text
    $l.Save()
}
function Invoke-Setup([string[]]$Extra, [string]$Log) {
    $p = Start-Process -FilePath $Setup -ArgumentList (@('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/DIR=`"$app`"", "/LOG=`"$Log`"") + $Extra) -Wait -PassThru
    return $p.ExitCode
}
function Invoke-Uninstall([string]$Log) {
    $p = Start-Process -FilePath (Join-Path $app 'unins000.exe') -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$Log`"" -Wait -PassThru
    return $p.ExitCode
}
function Wait-Until([scriptblock]$Done, [int]$Seconds = 60) {
    $end = [DateTime]::UtcNow.AddSeconds($Seconds)
    while (-not (& $Done)) {
        if ([DateTime]::UtcNow -gt $end) { return $false }
        Start-Sleep -Milliseconds 500
    }
    return $true
}
function Expect-Installed([bool]$Desktop) {
    foreach ($n in 'hand.exe', 'hand-desktop.exe', 'hand.ico') { Expect (Test-Path -LiteralPath (Join-Path $bin $n)) "$n is not in $bin" }
    Expect ((Test-Path -LiteralPath (Join-Path $bin 'hand-iroh.exe')) -eq [bool]$Iroh) "hand-iroh.exe should $(if ($Iroh) { 'be' } else { 'not be' }) in $bin"
    Expect (Test-Path -LiteralPath (Join-Path $app 'unins000.exe')) 'no uninstaller'
    Expect ((Get-FileHash -LiteralPath (Join-Path $bin 'hand.ico')).Hash -eq (Get-FileHash -LiteralPath $icon).Hash) 'hand.ico is not the one in the repository'
    Expect (Test-UninstallKey) 'no uninstall entry in HKCU'
    Expect ((Get-PathCount) -eq 1) "the user PATH holds $(Get-PathCount) entries for $bin, want 1"
    $first = @(& (Join-Path $bin 'hand.exe') version)[0]
    Expect ($first -match '^version: \d+\.\d+\.\d+$') "hand.exe version printed '$first'"
    Expect ((Test-Path -LiteralPath $deskLnk) -eq $Desktop) "the desktop icon should $(if ($Desktop) { 'exist' } else { 'not exist' })"
}
function Expect-Removed {
    Expect (Wait-Until { -not (Test-Path -LiteralPath $app) }) "$app is still there"
    Expect (-not (Test-Path -LiteralPath $deskLnk)) 'the desktop icon is still there'
    Expect (-not (Test-UninstallKey)) 'the uninstall entry is still in HKCU'
    Expect ((Get-PathCount) -eq 0) "$bin is still on the user PATH"
}
function Expect-Kept {
    foreach ($k in $keep) { Expect (Test-Path -LiteralPath $k) "$k was removed" }
}

$logs = Join-Path $Work 'logs'
New-Item -ItemType Directory -Path $logs, (Split-Path $keep[0]), $drafts, $fleet, (Join-Path $Work 'cwd'), (Join-Path $Work 'home') -Force | Out-Null
foreach ($k in $keep) { Set-Content -LiteralPath $k -Value 'keep' }
Expect (-not (Test-Path -LiteralPath $lnk)) "$lnk exists before the install"
Expect ((Get-PathCount) -eq 0) "$bin is on the user PATH before the install"
$board = $null
$stand = $null
$server = $null
$own = $null
try {
    Write-Host '== silent install, with the PATH entry already there in variable form'
    $env:HAND_SETUP_CHECK = $Work
    Add-UserPath '%HAND_SETUP_CHECK%\app\bin'
    Expect ((Get-PathCount) -eq 1) 'the seeded PATH entry is not read back as the install folder'
    Expect ((Invoke-Setup @() (Join-Path $logs 'install.log')) -eq 0) 'the silent install failed'
    Expect-Installed $false
    Expect ((Get-LiteralCount) -eq 0) "the install added $bin beside the entry that already named it"
    $l = Read-Link $lnk
    Expect ($l.Target -eq (Join-Path $bin 'hand-desktop.exe')) "the shortcut targets $($l.Target)"
    Expect ($l.Dir -eq $bin) "the shortcut starts in $($l.Dir)"
    Expect ($l.Icon -eq "$(Join-Path $bin 'hand.ico'),0") "the shortcut's icon is $($l.Icon)"
    Expect ($l.Description -eq $description) "the shortcut's description is '$($l.Description)'"
    $env:SECONDHAND_HOME = Join-Path $Work 'home'
    Push-Location (Join-Path $Work 'cwd')
    try { $doctor = (@(& (Join-Path $bin 'hand.exe') doctor 2>&1 | Out-String) -join '') }
    finally { Pop-Location }
    Expect ($doctor -match '(?m)^\s*start menu shortcut,ok,') "hand doctor does not call the shortcut ok:`n$doctor"

    Write-Host '== silent install over the install'
    Expect ((Invoke-Setup @() (Join-Path $logs 'reinstall.log')) -eq 0) 'the second silent install failed'
    Expect-Installed $false

    Write-Host '== a Board of this install blocks the uninstall'
    $env:SECONDHAND_HOME = Join-Path $Work 'home'
    $board = Start-Process -FilePath (Join-Path $bin 'hand.exe') -ArgumentList 'board', '--addr', '127.0.0.1:0' -WorkingDirectory (Join-Path $Work 'cwd') -PassThru -WindowStyle Hidden
    Start-Sleep -Seconds 5
    Expect (-not $board.HasExited) 'the Board did not stay up'
    $code = Invoke-Uninstall (Join-Path $logs 'uninstall-blocked.log')
    Expect ($code -ne 0) 'the uninstall ran while a Board was up'
    Expect (Test-Path -LiteralPath (Join-Path $bin 'hand.exe')) 'the blocked uninstall removed hand.exe'
    Expect ((Get-Content -Raw -LiteralPath (Join-Path $logs 'uninstall-blocked.log')) -match 'hand board stop') 'the log does not name hand board stop'
    Expect ((Get-PathCount) -eq 1) 'the blocked uninstall changed the user PATH'
    & (Join-Path $bin 'hand.exe') board stop
    Expect (Wait-Until { $board.Refresh(); $board.HasExited } 30) 'hand board stop did not end the Board'
    $board = $null

    Write-Host '== a Luvus server of a fleet blocks the uninstall, one of no fleet does not'
    $id = 'f0123456789ab'
    $index = Join-Path $env:SECONDHAND_HOME 'index'
    $mine = Join-Path $fleet 'luvus\windows-amd64\0.0.0-check\luvus.exe'
    $other = Join-Path $Work 'own\luvus.exe'
    New-Item -ItemType Directory -Path $index, (Split-Path $mine), (Split-Path $other) -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $index $id) -Value $fleet
    foreach ($exe in $mine, $other) { Copy-Item -LiteralPath (Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe') -Destination $exe -Force }
    $server = Start-Process -FilePath $mine -ArgumentList '-NoProfile', '-Command', 'Start-Sleep -Seconds 600' -PassThru -WindowStyle Hidden
    $own = Start-Process -FilePath $other -ArgumentList '-NoProfile', '-Command', 'Start-Sleep -Seconds 600' -PassThru -WindowStyle Hidden
    $code = Invoke-Uninstall (Join-Path $logs 'uninstall-server.log')
    Expect ($code -ne 0) "the uninstall ran while a fleet's Luvus server was up"
    Expect (Test-Path -LiteralPath (Join-Path $bin 'hand.exe')) 'the blocked uninstall removed hand.exe'
    $said = Get-Content -Raw -LiteralPath (Join-Path $logs 'uninstall-server.log')
    Expect ($said.Contains("& '$mine' --session secondhand-$id server stop")) "the log does not name the command that ends the fleet's server:`n$said"
    Expect (-not $said.Contains($other)) 'the log names a Luvus of no fleet'
    $server.Refresh()
    Expect (-not $server.HasExited) "the blocked uninstall ended the fleet's server"

    Write-Host '== with HOME set and no SECONDHAND_HOME, the fleets are those under HOME'
    $oldHome = $env:HOME
    $env:HOME = Join-Path $Work 'posix'
    New-Item -ItemType Directory -Path (Join-Path $env:HOME '.secondhand\index') -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $env:HOME ".secondhand\index\$id") -Value $fleet
    Remove-Item Env:SECONDHAND_HOME
    Expect ((Invoke-Uninstall (Join-Path $logs 'uninstall-home.log')) -ne 0) "the uninstall ran while the server of a fleet under HOME was up"
    Expect ((Get-Content -Raw -LiteralPath (Join-Path $logs 'uninstall-home.log')).Contains("--session secondhand-$id server stop")) 'the log does not name the server of the fleet under HOME'
    $env:SECONDHAND_HOME = Join-Path $Work 'home'
    $env:HOME = $oldHome
    Stop-Process -Id $server.Id -Force
    Expect (Wait-Until { $server.Refresh(); $server.HasExited } 30) "the stand-in server did not stop"
    $server = $null

    Write-Host '== an open window is closed, leftovers go, kept folders stay'
    Copy-Item -LiteralPath (Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe') -Destination (Join-Path $bin 'hand-desktop.exe') -Force
    $form = 'Add-Type -AssemblyName System.Windows.Forms; [Windows.Forms.Application]::Run((New-Object Windows.Forms.Form))'
    $stand = Start-Process -FilePath (Join-Path $bin 'hand-desktop.exe') -ArgumentList '-NoProfile', '-Command', $form -PassThru
    Expect (Wait-Until { $stand.Refresh(); $stand.MainWindowHandle -ne 0 } 30) 'the stand-in window did not open'
    Set-Content -LiteralPath (Join-Path $bin 'hand.exe.old') -Value 'old'
    Set-Content -LiteralPath (Join-Path $bin 'hand-iroh.exe.old-0123') -Value 'old'
    Expect ((Invoke-Uninstall (Join-Path $logs 'uninstall.log')) -eq 0) 'the silent uninstall failed'
    Expect (Wait-Until { $stand.Refresh(); $stand.HasExited } 30) 'the uninstall left the window open'
    $stand = $null
    Expect-Removed
    Expect (-not (Test-Path -LiteralPath $lnk)) 'the Start Menu shortcut is still there'
    Expect-Kept
    $own.Refresh()
    Expect (-not $own.HasExited) 'the uninstall ended a Luvus of no fleet'
    Remove-Item Env:SECONDHAND_HOME

    Write-Host '== a shortcut that is not Hand''s, and the desktop icon'
    Write-Link $lnk $foreign
    Expect ((Invoke-Setup @('/TASKS="desktopicon"') (Join-Path $logs 'install-foreign.log')) -eq 0) 'the install beside a foreign shortcut failed'
    Expect-Installed $true
    Expect ((Read-Link $lnk).Description -eq $foreign) 'the install replaced a Hand.lnk that is not Hand''s'
    Expect ((Read-Link $deskLnk).Description -eq $description) 'the desktop icon is not Hand''s'
    Expect ((Invoke-Uninstall (Join-Path $logs 'uninstall-foreign.log')) -eq 0) 'the second silent uninstall failed'
    Expect-Removed
    Expect ((Test-Path -LiteralPath $lnk) -and (Read-Link $lnk).Description -eq $foreign) 'the uninstall removed a Hand.lnk that is not Hand''s'
    Expect-Kept

    Write-Host '== a desktop icon that is not Hand''s'
    Remove-Item -LiteralPath $lnk -Force
    Write-Link $deskLnk $foreign
    Expect ((Invoke-Setup @('/TASKS="desktopicon"') (Join-Path $logs 'install-foreign-desktop.log')) -eq 0) 'the install beside a foreign desktop icon failed'
    Expect ((Read-Link $deskLnk).Description -eq $foreign) 'the install replaced a desktop Hand.lnk that is not Hand''s'
    Expect (Test-Path -LiteralPath $lnk) 'the Start Menu shortcut is missing'
    Expect ((Invoke-Uninstall (Join-Path $logs 'uninstall-foreign-desktop.log')) -eq 0) 'the third silent uninstall failed'
    Expect ((Test-Path -LiteralPath $deskLnk) -and (Read-Link $deskLnk).Description -eq $foreign) 'the uninstall removed a desktop Hand.lnk that is not Hand''s'
    Expect (-not (Test-Path -LiteralPath $lnk)) 'the Start Menu shortcut is still there'
    Expect-Kept
    Write-Host 'the wizard installs and removes what it should, and keeps what it should'
}
finally {
    foreach ($p in $board, $stand, $server, $own) { if ($p) { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue } }
    Remove-Item Env:SECONDHAND_HOME, Env:HAND_SETUP_CHECK -ErrorAction SilentlyContinue
    if ((Test-Path -LiteralPath $deskLnk) -and (Read-Link $deskLnk).Description -eq $foreign) { Remove-Item -LiteralPath $deskLnk -Force }
    if ((Test-Path -LiteralPath $lnk) -and (Read-Link $lnk).Description -eq $foreign) { Remove-Item -LiteralPath $lnk -Force }
    Remove-Item -LiteralPath (Split-Path $keep[0]) -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $keep[1] -Force -ErrorAction SilentlyContinue
    if (-not $hadSecondhand -and -not (Get-ChildItem -LiteralPath $secondhand -Force -ErrorAction SilentlyContinue)) {
        Remove-Item -LiteralPath $secondhand -Force -ErrorAction SilentlyContinue
    }
}
