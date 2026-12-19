[CmdletBinding()]
param(
  [Parameter(Mandatory=$true)][string]$Version,
  [Parameter(Mandatory=$true)][string]$ISCC,
  [Parameter(Mandatory=$true)][string]$Launcher,
  [Parameter(Mandatory=$true)][string]$LauncherSHA256,
  [Parameter(Mandatory=$true)][string]$Addon,
  [Parameter(Mandatory=$true)][string]$AddonSHA256,
  [Parameter(Mandatory=$true)][string]$Extension,
  [Parameter(Mandatory=$true)][string]$ExtensionSHA256,
  [Parameter(Mandatory=$true)][string]$Output
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
if ($Version -cnotmatch '^(0|[1-9][0-9]{0,8})(\.(0|[1-9][0-9]{0,8})){2}$') { throw 'Invalid exact version' }
if (Test-Path -LiteralPath $Output) { throw 'Choose a fresh build output directory' }
if ([IO.Path]::GetFileName($ISCC) -ine 'ISCC.exe') { throw 'Choose the installed Inno Setup compiler' }
$compiler = (Resolve-Path -LiteralPath $ISCC).Path
if (-not (Test-Path -LiteralPath $compiler -PathType Leaf)) { throw 'Inno Setup compiler does not exist' }
$outDir = (New-Item -ItemType Directory -Path $Output).FullName
function Invoke-CompilerProbe([string[]]$Arguments) {
  $start = [Diagnostics.ProcessStartInfo]::new()
  $start.FileName = $compiler
  $start.WorkingDirectory = $outDir
  $start.UseShellExecute = $false
  $start.CreateNoWindow = $true
  $start.RedirectStandardOutput = $true
  $start.RedirectStandardError = $true
  foreach ($argument in $Arguments) { [void]$start.ArgumentList.Add($argument) }
  $process = [Diagnostics.Process]::Start($start)
  try {
    $stdout = $process.StandardOutput.ReadToEndAsync()
    $stderr = $process.StandardError.ReadToEndAsync()
    if (-not $process.WaitForExit(20000)) {
      $process.Kill($true)
      throw 'Inno Setup probe timed out'
    }
    [pscustomobject]@{
      Code=$process.ExitCode
      Stdout=$stdout.GetAwaiter().GetResult()
      Stderr=$stderr.GetAwaiter().GetResult()
    }
  } finally { $process.Dispose() }
}
# In release 6.7.1 /? deliberately exits 1 and prints only the major version.
# Verify the real compiler engine through its exact banner on an inert, no-output script.
$help = Invoke-CompilerProbe @('/?')
$helpHead = @($help.Stdout -split '\r?\n' | Where-Object { $_ -ceq 'Inno Setup 6 Command-Line Compiler' })
$helpUsage = @($help.Stderr -split '\r?\n' | Where-Object { $_ -cmatch '^Usage:[ \t]+iscc \[options\] scriptfile\.iss$' })
if ($help.Code -ne 1 -or $helpHead.Count -ne 1 -or $helpUsage.Count -ne 1) {
  throw "Expected exact Inno Setup 6 help identity and usage exit 1, observed exit $($help.Code)"
}
$probe = Join-Path $outDir 'CompilerEngineProbe.iss'
@'
[Setup]
AppName=Swage Compiler Engine Probe
AppVersion=1.0
DefaultDirName={tmp}\Swage Compiler Engine Probe
Output=no
Uninstallable=no
'@ | Set-Content -LiteralPath $probe -Encoding ascii
$engine = Invoke-CompilerProbe @('/O-', $probe)
$versionLines = @($engine.Stdout -split '\r?\n' | Where-Object { $_ -clike 'Compiler engine version:*' })
$expectedBanner = 'Compiler engine version: Inno Setup 6.7.1'
Write-Host "ISCC help identity verified (expected exit $($help.Code)); engine probe exited $($engine.Code)."
if ($versionLines.Count -eq 1) { Write-Host $versionLines[0] }
if ($engine.Code -ne 0 -or $versionLines.Count -ne 1 -or $versionLines[0] -cne $expectedBanner -or
    @(Get-ChildItem -LiteralPath $outDir -Filter '*.exe' -File).Count -ne 0) {
  if ($engine.Stderr) { Write-Host $engine.Stderr }
  throw 'Inno Setup engine did not prove exact version 6.7.1 in the no-output compiler probe'
}
[ordered]@{
  ExpectedEngineVersion='6.7.1'
  CompilerEngineBanner=$versionLines[0]
  HelpExitCode=$help.Code
  NoOutputProbeExitCode=$engine.Code
  FileVersionMetadata=(Get-Item -LiteralPath $compiler).VersionInfo.FileVersion
  ISCCSHA256=(Get-FileHash -Algorithm SHA256 -LiteralPath $compiler).Hash.ToLowerInvariant()
} | ConvertTo-Json -Depth 2 | Set-Content -Encoding utf8 -LiteralPath (Join-Path $outDir 'INNO-COMPILER-PROOF.json')
$payload = Join-Path $outDir 'payload'
& python (Join-Path $PSScriptRoot 'prepare_payload.py') --version $Version --launcher $Launcher --launcher-sha256 $LauncherSHA256 --addon $Addon --addon-sha256 $AddonSHA256 --extension $Extension --extension-sha256 $ExtensionSHA256 --output $payload
if ($LASTEXITCODE -ne 0) { throw 'Payload preparation failed' }
& $compiler "/DPayloadRoot=$payload" "/DReleaseVersion=$Version" "/O$outDir" (Join-Path $PSScriptRoot 'setup.iss')
if ($LASTEXITCODE -ne 0) { throw 'Inno Setup compilation failed' }
$artifact = Join-Path $outDir "Swage-Studio-$Version-Windows-x64-Setup.exe"
if (-not (Test-Path -LiteralPath $artifact -PathType Leaf)) { throw 'Expected setup executable was not built' }
$sum = (Get-FileHash -Algorithm SHA256 -LiteralPath $artifact).Hash.ToLowerInvariant()
"$sum  $([IO.Path]::GetFileName($artifact))" | Set-Content -Encoding ascii (Join-Path $outDir 'SHA256SUMS.txt')
Write-Output $artifact
