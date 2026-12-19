[CmdletBinding()]
param([Parameter(Mandatory=$true)][string]$Output)
$ErrorActionPreference = 'Stop'
$base = 'https://download.blender.org/release/Blender5.3'
$name = 'blender-5.3.0-windows-x64.zip'
$expectedBytes = 425299259
if (Test-Path -LiteralPath $Output) { throw 'Choose a fresh isolated CI fixture folder' }
$root = (New-Item -ItemType Directory -Path $Output).FullName
$checkFile = Join-Path $root 'blender-5.3.0.sha256'
Invoke-WebRequest -Uri "$base/blender-5.3.0.sha256" -OutFile $checkFile -TimeoutSec 40 -MaximumRedirection 0
$check = Get-Content -LiteralPath $checkFile -Raw -Encoding utf8
$pattern = '^([0-9A-Fa-f]{64})\s+\*?' + [regex]::Escape($name) + '$'
$match = @($check -split '\r?\n' | ForEach-Object {
  [regex]::Match($_.Trim(), $pattern, [Text.RegularExpressions.RegexOptions]::CultureInvariant)
} | Where-Object Success)
if ($match.Count -ne 1) { throw 'Official Blender checksum did not give one exact ZIP entry' }
$expected = $match[0].Groups[1].Value.ToLowerInvariant()
$receipt = Join-Path $root 'OFFICIAL-BLENDER-SHA256.txt'
"$expected  $name" | Set-Content -Encoding ascii $receipt
$zip = Join-Path $root $name
Invoke-WebRequest -Uri "$base/$name" -OutFile $zip -TimeoutSec 300 -MaximumRedirection 0
if ((Get-Item -LiteralPath $zip).Length -ne $expectedBytes -or
    (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLowerInvariant() -cne $expected) {
  throw 'Official fixture bytes failed length or checksum'
}
$unzipped = Join-Path $root 'Verified Blender portable'
Expand-Archive -LiteralPath $zip -DestinationPath $unzipped
$exe = @(Get-ChildItem -LiteralPath $unzipped -Recurse -Filter 'blender.exe' -File)
if ($exe.Count -ne 1) { throw 'Official fixture did not contain one Blender executable' }
Write-Output $exe[0].FullName
