<#
.SYNOPSIS
Starts SnmpLens on a computer whose WebView2 is there, missing or broken, and
checks which window opens.

.DESCRIPTION
The classic window is drawn by the WebView2 runtime. Without it Wails offers to
download it and, refused or offline, ends the process; with one that does not
start, it ends it too. A person who had chosen that window then saw nothing at
all, start after start (#377). internal/windowpref decides which window opens;
what only Windows can say is whether the runtime is looked for where Wails looks,
whether a window that dies opening is known the next time, and whether a window
is on the screen in the end.

The runtime is hidden and broken in the registry, where its loader reads it, and
put back at the end. Run it on a disposable machine — the Upgrade workflow: it
deletes this account's SnmpLens configuration.
#>
param(
    # This branch's SnmpLens.exe.
    [Parameter(Mandatory)][string]$Exe
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3

$failures = [System.Collections.Generic.List[string]]::new()

function Check([bool]$ok, [string]$what) {
    if ($ok) {
        Write-Host "  ok    $what"
    } else {
        Write-Host "  FAIL  $what" -ForegroundColor Red
        $failures.Add($what)
    }
}

function Step([string]$what) { Write-Host "`n== $what" }

Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;

public static class Win {
    delegate bool EnumProc(IntPtr hwnd, IntPtr lParam);
    [DllImport("user32.dll")] static extern bool EnumWindows(EnumProc f, IntPtr l);
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetClassName(IntPtr h, StringBuilder s, int n);

    // The classes of the windows these processes show.
    public static List<string> Classes(int[] pids) {
        var set = new HashSet<uint>();
        foreach (var p in pids) set.Add((uint)p);
        var found = new List<string>();
        EnumWindows((h, l) => {
            uint pid;
            GetWindowThreadProcessId(h, out pid);
            if (set.Contains(pid) && IsWindowVisible(h)) {
                var s = new StringBuilder(256);
                GetClassName(h, s, s.Capacity);
                found.Add(s.ToString());
            }
            return true;
        }, IntPtr.Zero);
        return found;
    }
}
'@

$Exe = (Resolve-Path $Exe).Path
$work = Join-Path ([IO.Path]::GetTempPath()) 'snmplens-classic'
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Path $work | Out-Null
$dataDir = Join-Path $env:APPDATA 'SnmpLens'
$choice = Join-Path $dataDir 'window.json'
$mark = Join-Path $dataDir 'classic.opening'
# Where WebView2 keeps what the classic window stored.
$kept = Join-Path $env:APPDATA ([IO.Path]::GetFileName($Exe))

# --- The runtime, as its loader finds it -----------------------------------

$roots = 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\ClientState', 'HKCU:\Software\Microsoft\EdgeUpdate\ClientState'
$runtimeId = '{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
$installed = @(foreach ($root in $roots) {
        foreach ($key in Get-ChildItem $root -ErrorAction SilentlyContinue) {
            $folder = $key.GetValue('EBWebView')
            if ($folder) { [pscustomobject]@{ Path = $key.PSPath; Id = $key.PSChildName; Folder = $folder } }
        }
    })

function Show-Runtime { foreach ($r in $installed) { Set-ItemProperty -Path $r.Path -Name EBWebView -Value $r.Folder } }
function Hide-Runtime { foreach ($r in $installed) { Set-ItemProperty -Path $r.Path -Name EBWebView -Value '' } }
# A runtime whose registration is whole and whose library is not one: what an
# interrupted update leaves.
function Break-Runtime {
    Hide-Runtime
    $broken = Join-Path $work '200.0.0.0'
    New-Item -ItemType Directory -Force -Path (Join-Path $broken 'EBWebView\x64') | Out-Null
    Set-Content -Path (Join-Path $broken 'EBWebView\x64\EmbeddedBrowserWebView.dll') -Value 'not a library'
    $r = $installed | Where-Object Id -EQ $runtimeId | Select-Object -First 1
    Set-ItemProperty -Path $r.Path -Name EBWebView -Value $broken
}

# --- SnmpLens --------------------------------------------------------------

function Stop-App {
    foreach ($p in Get-Process -Name SnmpLens -ErrorAction SilentlyContinue) {
        Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
        $p.WaitForExit(15000) | Out-Null
    }
}

$run = 0
# Starts SnmpLens and says what it shows: 'native', 'classic', 'dialog' for a
# system message box, 'gone' when it ended with nothing on the screen.
function Start-App([string[]]$Arguments = @(), [int]$Seconds = 60) {
    Stop-App
    $script:run++
    $script:log = Join-Path $work "$script:run.log"
    $with = @{ FilePath = $Exe; RedirectStandardError = $script:log }
    if ($Arguments.Count) { $with.ArgumentList = $Arguments }
    Start-Process @with
    $deadline = (Get-Date).AddSeconds($Seconds)
    $goneSince = $null
    while ((Get-Date) -lt $deadline) {
        Start-Sleep -Milliseconds 500
        $pids = @(Get-Process -Name SnmpLens -ErrorAction SilentlyContinue | ForEach-Object Id)
        if (-not $pids.Count) {
            # A hand-over ends one copy just before the next is there.
            if (-not $goneSince) { $goneSince = Get-Date }
            if (((Get-Date) - $goneSince).TotalSeconds -gt 5) { return 'gone' }
            continue
        }
        $goneSince = $null
        $classes = [Win]::Classes($pids)
        if ($classes -contains '#32770') { return 'dialog' }
        if ($classes -contains 'wailsWindow') { return 'classic' }
        if ($classes.Count) { return 'native' }
    }
    return 'nothing'
}

function Get-Log { [string](Get-Content -Raw $script:log -ErrorAction SilentlyContinue) }
function Get-Choice { if (Test-Path $choice) { Get-Content -Raw $choice | ConvertFrom-Json -AsHashtable } else { @{} } }
function Set-Choice([hashtable]$c) {
    New-Item -ItemType Directory -Force -Path $dataDir | Out-Null
    Set-Content -Path $choice -Encoding utf8NoBOM -Value ($c | ConvertTo-Json)
}
function Check-Opens([string]$got, [string]$want, [string]$why, [string]$what) {
    Check ($got -eq $want) "$what opens the $want window (got: $got)"
    $said = if ((Get-Log) -match 'opening the native window instead of the classic one: (\w+)') { $Matches[1] } else { '' }
    Check ($said -eq $why) "it says why: '$why' (said: '$said')"
    if ($got -ne $want -or $said -ne $why) { Write-Host (Get-Log) }
}
function Wait-Gone([string]$path, [int]$seconds = 40) {
    $deadline = (Get-Date).AddSeconds($seconds)
    while ((Test-Path $path) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 500 }
    return -not (Test-Path $path)
}

Step 'The WebView2 of this machine'
foreach ($r in $installed) { Write-Host "  $($r.Id)  $($r.Folder)" }
if (-not ($installed | Where-Object Id -EQ $runtimeId)) { throw 'no WebView2 runtime here: nothing to compare with' }

try {
    Stop-App
    Remove-Item $dataDir, $kept -Recurse -Force -ErrorAction SilentlyContinue

    Step 'Missing, on a new installation'
    Hide-Runtime
    Check-Opens (Start-App) 'native' '' 'a first start'

    Step 'Missing, after a run with no window'
    Stop-App
    Remove-Item $dataDir -Recurse -Force
    $headless = Start-Process -FilePath $Exe -ArgumentList '--headless' -PassThru
    $deadline = (Get-Date).AddSeconds(40)
    while (-not (Test-Path (Join-Path $dataDir 'monitoring.db')) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 500 }
    Start-Sleep -Seconds 2
    Stop-Process -Id $headless.Id -Force
    Check (Test-Path (Join-Path $dataDir 'monitoring.db')) '--headless made the directory'
    Check-Opens (Start-App) 'native' '' 'a start that has nothing to hand over'
    Check (-not (Get-Choice).ContainsKey('owed')) 'and owes nothing'

    Step 'Missing, with the classic window chosen'
    Set-Choice @{ window = 'webview' }
    Check-Opens (Start-App) 'native' 'missing' 'the classic window chosen'
    Check ((Get-Choice).window -eq 'webview') 'the choice is kept for the day the runtime is there'
    Check-Opens (Start-App 'webview') 'native' 'missing' 'SnmpLens webview'

    Step 'Back'
    Show-Runtime
    Check-Opens (Start-App) 'classic' '' 'the classic window chosen'
    Check (Wait-Gone $mark) 'it is known to have opened'
    Check (Test-Path (Join-Path $kept 'EBWebView')) "it stores what it keeps in $kept"

    Step 'Broken'
    Break-Runtime
    $got = Start-App
    Write-Host "  the first start: $got"
    Check ($got -ne 'classic') 'a broken runtime draws no window'
    if ($got -ne 'native') { Check-Opens (Start-App) 'native' 'failed' 'the start after it' }
    Show-Runtime
    Check-Opens (Start-App) 'native' 'failed' 'the next one, until it is tried again'
    Check-Opens (Start-App 'webview') 'classic' '' 'SnmpLens webview'
    Check (Wait-Gone $mark) 'it is known to have opened'
    Check-Opens (Start-App) 'classic' '' 'the start after it'

    Step 'Missing, after an update from 1.11 or earlier'
    Check (Wait-Gone $mark) 'the classic window has opened'
    Stop-App
    Hide-Runtime
    Remove-Item $choice -Force
    Remove-Item (Join-Path $dataDir 'state') -Recurse -Force -ErrorAction SilentlyContinue
    Check-Opens (Start-App) 'native' 'notHandedOver' 'a start with settings to hand over'
    Check ([bool](Get-Choice)['owed']) 'they are still owed'
    Stop-App
    # What the native window wrote meanwhile must not end it.
    New-Item -ItemType Directory -Force -Path (Join-Path $dataDir 'state') | Out-Null
    Set-Content -Path (Join-Path $dataDir 'state\settings.state') -Encoding utf8NoBOM -NoNewline -Value '{"theme":"light","targets":"192.0.2.9"}'
    Check-Opens (Start-App) 'native' 'notHandedOver' 'the next start'
    Show-Runtime
    Check-Opens (Start-App -Seconds 90) 'native' '' 'the start that hands them over'
    Check (-not (Get-Choice).ContainsKey('owed')) 'they are owed no longer'
    $settings = Get-Content -Raw (Join-Path $dataDir 'state\settings.state') | ConvertFrom-Json
    Check ($settings.theme -eq 'light' -and $settings.targets -match '192\.0\.2\.9') 'what was set meanwhile is kept'
} finally {
    Stop-App
    Show-Runtime
}

if ($failures.Count) {
    Write-Host "`n$($failures.Count) failed:" -ForegroundColor Red
    $failures | ForEach-Object { Write-Host "  - $_" }
    exit 1
}
Write-Host "`nall passed"
