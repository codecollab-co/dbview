<#
.SYNOPSIS
Installs the dbview CLI on Windows.

.DESCRIPTION
  install-cli.ps1 -BaseUrl https://releases.example/dbview -Version 1.2.3 [-Dir <folder>] [-Skill]
  install-cli.ps1 -From .\dbview_1.2.3_windows_amd64.zip -Checksums .\checksums.txt [-Dir <folder>]

Release layout (one folder per version):
  <BaseUrl>/<Version>/dbview_<Version>_windows_<arch>.zip   (contains dbview.exe)
  <BaseUrl>/<Version>/checksums.txt                         (sha256, "<hash>  <file name>" lines)
<arch> is amd64 or arm64. There is no built-in download address: pass -BaseUrl or set DBVIEW_RELEASE_URL.
The archive is never installed without a matching checksum.
#>
[CmdletBinding()]
param(
  [string]$BaseUrl = $env:DBVIEW_RELEASE_URL,
  [string]$Version = $env:DBVIEW_VERSION,
  [string]$Dir = $(if ($env:DBVIEW_INSTALL_DIR) { $env:DBVIEW_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'dbview\bin' }),
  [string]$From,
  [string]$Checksums,
  [switch]$Skill
)
$ErrorActionPreference = 'Stop'

function Fail([string]$Message) { throw "install-cli: $Message" }

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
  'AMD64' { 'amd64' }
  'ARM64' { 'arm64' }
  default { Fail "unsupported CPU $($env:PROCESSOR_ARCHITECTURE)" }
}

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("dbview-install-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  if ($From) {
    if (-not (Test-Path -LiteralPath $From)) { Fail "no such file: $From" }
    if (-not $Checksums) { Fail '-From needs -Checksums <file> so the archive can be verified' }
    if (-not (Test-Path -LiteralPath $Checksums)) { Fail "no such file: $Checksums" }
    $archive = $From
    $name = Split-Path -Leaf $From
  } else {
    if (-not $BaseUrl) { Fail 'no download address: pass -BaseUrl or set DBVIEW_RELEASE_URL (or use -From with a local archive)' }
    if (-not $Version) { Fail 'no version: pass -Version (for example 1.2.3)' }
    if (-not $BaseUrl.StartsWith('https://')) { Fail 'the download address must start with https://' }
    $name = "dbview_${Version}_windows_${arch}.zip"
    $archive = Join-Path $tmp $name
    $Checksums = Join-Path $tmp 'checksums.txt'
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Version/$name" -OutFile $archive
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Version/checksums.txt" -OutFile $Checksums
  }

  $line = Get-Content -LiteralPath $Checksums | Where-Object { ($_ -split '\s+', 2)[1] -in @($name, "*$name") } | Select-Object -First 1
  if (-not $line) { Fail "checksums file has no entry for $name" }
  $expected = ($line -split '\s+')[0].ToLowerInvariant()
  $actual = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($expected -ne $actual) { Fail "checksum mismatch for $name (expected $expected, got $actual); nothing was installed" }

  $unpacked = Join-Path $tmp 'unpacked'
  Expand-Archive -LiteralPath $archive -DestinationPath $unpacked
  $exe = Join-Path $unpacked 'dbview.exe'
  if (-not (Test-Path -LiteralPath $exe)) { Fail 'the archive does not contain dbview.exe' }

  New-Item -ItemType Directory -Force -Path $Dir | Out-Null
  $target = Join-Path $Dir 'dbview.exe'
  $staged = Join-Path $Dir 'dbview.exe.new'
  Copy-Item -LiteralPath $exe -Destination $staged -Force
  Move-Item -LiteralPath $staged -Destination $target -Force
  Write-Host "Installed dbview to $target"

  $onPath = ($env:PATH -split ';') -contains $Dir
  if (-not $onPath) { Write-Host "Note: $Dir is not on your PATH. Add it to run ``dbview`` from anywhere." }

  if ($Skill) {
    & $target skill install --client claude-code
    & $target skill install --client codex
  }
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
