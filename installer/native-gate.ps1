[CmdletBinding()]
param(
  [Parameter(Mandatory=$true)][string]$Setup,
  [Parameter(Mandatory=$true)][string]$SetupSHA256,
  [Parameter(Mandatory=$true)][string]$Blender,
  [Parameter(Mandatory=$true)][string]$LiveWindowProbe,
  [Parameter(Mandatory=$true)][string]$JobFixture,
  [Parameter(Mandatory=$true)][string]$Evidence,
  [switch]$RequireStandardUser
)
$ErrorActionPreference = 'Stop'
if (-not [Environment]::UserInteractive) { throw 'This gate needs an interactive Windows desktop.' }
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
$admin = $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if ($RequireStandardUser -and $admin) { throw 'This gate requested a non-admin account.' }
$setupExe = (Resolve-Path -LiteralPath $Setup).Path
$blenderExe = (Resolve-Path -LiteralPath $Blender).Path
$test = (Resolve-Path -LiteralPath $LiveWindowProbe).Path
$job = (Resolve-Path -LiteralPath $JobFixture).Path
$install = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Programs\Swage Studio'
$registry = 'HKCU:\Software\Swage Studio'
if (Test-Path -LiteralPath $Evidence) { throw 'Choose a fresh evidence directory' }
if ((Test-Path -LiteralPath $install) -or (Test-Path -LiteralPath $registry) -or (Get-Process -Name blender -ErrorAction SilentlyContinue)) {
  throw 'Use a fresh disposable Windows account with no existing Swage Studio or Blender process.'
}
if ($SetupSHA256 -cnotmatch '^[0-9a-f]{64}$' -or (Get-FileHash -Algorithm SHA256 -LiteralPath $setupExe).Hash.ToLowerInvariant() -cne $SetupSHA256) {
  throw 'Check the exact Setup.exe SHA'
}
$folder = (New-Item -ItemType Directory -Path $Evidence).FullName
function Record-Stage([string]$Stage) {
  Write-Host "SWAGE_NATIVE $Stage"
  Add-Content -Encoding ascii -LiteralPath (Join-Path $folder 'NATIVE-STAGES.txt') -Value $Stage
}
Record-Stage 'checking-exact-setup'
$keep = Join-Path $folder 'Existing project.blend'
'preservation sentinel, not an actual Blender scene' | Set-Content -Encoding ascii $keep
$before = (Get-FileHash -Algorithm SHA256 -LiteralPath $keep).Hash
function DirectStart([string]$Executable, [string[]]$Arguments, [System.Collections.IDictionary]$Overrides = $null) {
  $start = [Diagnostics.ProcessStartInfo]::new()
  $start.FileName = $Executable
  $start.WorkingDirectory = Split-Path -Parent $Executable
  $start.UseShellExecute = $false
  foreach ($arg in $Arguments) { [void]$start.ArgumentList.Add($arg) }
  if ($null -ne $Overrides) {
    foreach ($key in @($start.Environment.Keys)) {
      if ($key -match '^(BLENDER_|PYTHON|OCIO$)') { [void]$start.Environment.Remove($key) }
    }
    foreach ($key in $Overrides.Keys) { $start.Environment[$key] = $Overrides[$key] }
  }
  return [Diagnostics.Process]::Start($start)
}
function Wait-Exact([Diagnostics.Process]$Child, [int]$Milliseconds, [string]$What) {
  if (-not $Child.WaitForExit($Milliseconds)) {
    $Child.Kill($true)
    throw "$What timed out"
  }
  if ($Child.ExitCode -ne 0) { throw "$What failed, exit $($Child.ExitCode)" }
}
$setupChild = DirectStart $setupExe @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/SwageEditorOnly=1',
    '/ProfileMode=isolated', "/BlenderPath=$blenderExe", "/LOG=$(Join-Path $folder 'setup.log')")
Wait-Exact $setupChild 90000 'setup'
Record-Stage 'setup-exited-successfully'
$values = Get-ItemProperty -LiteralPath $registry
if ($values.ProfileMode -cne 'isolated' -or $values.BlenderPath -cne $blenderExe) { throw 'Unexpected installed prerequisites or mode' }
$launcher = Join-Path $install 'SwageStudio.exe'
$launcherChild = DirectStart $launcher @()
Wait-Exact $launcherChild 15000 'installed Swage Studio launcher'
Record-Stage 'launcher-started-blender'
$nativeChild = $null
try {
  for ($i=0; $i -lt 80; $i++) {
    $candidates = @(Get-Process -Name blender -ErrorAction SilentlyContinue | Where-Object { $_.Path -ieq $blenderExe })
    if ($candidates.Count -gt 1) { throw 'Ambiguous Blender fixture process' }
    if ($candidates.Count -eq 1) {
      $nativeChild = $candidates[0]
      $nativeChild.Refresh()
      if ($nativeChild.MainWindowHandle -ne 0 -and $nativeChild.MainWindowTitle -match 'Blender') { break }
    }
    Start-Sleep -Milliseconds 250
  }
  if ($null -eq $nativeChild -or $nativeChild.HasExited -or $nativeChild.MainWindowHandle -eq 0 -or $nativeChild.MainWindowTitle -notmatch 'Blender') {
    throw 'Installed launcher did not open a real foreground Blender window'
  }
  $windowTitle = $nativeChild.MainWindowTitle
  Record-Stage 'ordinary-blender-window-observed'
  if (-not $nativeChild.CloseMainWindow() -or -not $nativeChild.WaitForExit(10000)) { throw 'Could not cleanly close the fixture window' }
  Record-Stage 'ordinary-blender-window-closed'
} finally {
  if ($null -ne $nativeChild -and -not $nativeChild.HasExited) { $nativeChild.Kill($true) }
}
# CI-only proof from the exact integrated editor checkout, not a product
# launcher feature. Use the installed addon, not a second editor source tree.
$profile = Join-Path $folder 'Disposable window profile'
$visual = Join-Path $folder 'Window evidence'
New-Item -ItemType Directory -Path $profile,$visual | Out-Null
$envOverrides = @{
  BLENDER_USER_RESOURCES = $profile
  BLENDER_USER_CONFIG = (Join-Path $profile 'config')
  BLENDER_USER_SCRIPTS = (Join-Path $install 'studio-scripts')
  BLENDER_USER_EXTENSIONS = (Join-Path $profile 'extensions')
  BLENDER_USER_DATAFILES = (Join-Path $profile 'datafiles')
}
$blenderChild = DirectStart $blenderExe @('--disable-autoexec','--offline-mode','--addons','swage_studio',
    '--python-exit-code','23','--python',$test,'--',$job,$visual) $envOverrides
Record-Stage 'foreground-probe-spawned'
function Wait-EditorProbe([Diagnostics.Process]$Child, [string]$Visual, [int]$Milliseconds) {
  $watch = [Diagnostics.Stopwatch]::StartNew()
  $fail = Join-Path $Visual 'FAIL.txt'
  $windowSeen = $false
  try {
    while ($watch.ElapsedMilliseconds -lt $Milliseconds) {
      $exited = $Child.WaitForExit(250)
      if (Test-Path -LiteralPath $fail -PathType Leaf) {
        Record-Stage 'foreground-probe-reported-error'
        throw 'Foreground Blender probe reported a test assertion or execution failure'
      }
      if ($exited) {
        if ($Child.ExitCode -ne 0) {
          Record-Stage 'foreground-probe-nonzero-exit'
          throw "Foreground Blender probe exited with code $($Child.ExitCode)"
        }
        Record-Stage 'foreground-probe-exited-successfully'
        return
      }
      if (-not $windowSeen) {
        $Child.Refresh()
        if ($Child.MainWindowHandle -ne 0) {
          $windowSeen = $true
          Record-Stage 'foreground-probe-window-observed'
        }
      }
    }
    Record-Stage 'foreground-probe-timeout'
    throw 'Blender foreground Review/Apply/Undo/Redo timed out'
  } finally {
    if (-not $Child.HasExited) {
      $Child.Kill($true)
      [void]$Child.WaitForExit(5000)
    }
    $Child.Dispose()
  }
}
Wait-EditorProbe $blenderChild $visual 120000
if (-not (Test-Path -LiteralPath (Join-Path $visual 'PASS.txt') -PathType Leaf) -or
    (Test-Path -LiteralPath (Join-Path $visual 'FAIL.txt')) -or
    @(Get-ChildItem -Path $visual -Filter '*.png' -File).Count -ne 4) {
  throw 'Missing or failed foreground proof'
}
$uninstall = @(Get-ChildItem -LiteralPath $install -Filter 'unins*.exe' -File)
if ($uninstall.Count -ne 1) { throw 'Missing or ambiguous uninstaller' }
$uninstallerChild = DirectStart $uninstall[0].FullName @('/VERYSILENT','/SUPPRESSMSGBOXES','/NORESTART')
Wait-Exact $uninstallerChild 90000 'uninstall'
Record-Stage 'uninstaller-exited-successfully'
if ((Test-Path -LiteralPath $launcher) -or (Test-Path -LiteralPath $registry) -or
    (Get-FileHash -Algorithm SHA256 -LiteralPath $keep).Hash -cne $before) { throw 'Uninstall did not preserve scoped state' }
@{
  SetupSHA256=$SetupSHA256
  AdministratorRunner=$admin
  StandardUserVerified=(-not $admin)
  ForegroundWindowTitle=$windowTitle
  ForegroundReviewApplyUndoRedo=$true
  IsolatedInstallAndUninstall=$true
  ProfilesTested=@('isolated')
} | ConvertTo-Json -Depth 3 | Set-Content -Encoding utf8 (Join-Path $folder 'NATIVE-SUMMARY.json')
