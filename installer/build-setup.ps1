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
$compilerVersion = (Get-Item -LiteralPath $compiler).VersionInfo.FileVersion
if ($compilerVersion -notmatch '^6\.7\.1(?:\.|$| )') { throw "Expected verified Inno Setup 6.7.1, found $compilerVersion" }
$outDir = (New-Item -ItemType Directory -Path $Output).FullName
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
