# Run in a fresh Windows PowerShell or pwsh process with a local a2p2.exe.
# Only the two release downloads are simulated. Use a disposable home.
param([Parameter(Mandatory=$true)][string]$Binary)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$fixture = (Resolve-Path -LiteralPath $Binary).ProviderPath
$installer = Join-Path $PSScriptRoot '..\install.ps1'
$root = Join-Path $env:LOCALAPPDATA ("a2p2 test " + [guid]::NewGuid())
$saved = @{}
foreach ($name in 'A2P2_HOME','A2P2_INSTALL_DIR','A2P2_VERSION','A2P2_VERIFY_ATTESTATION') {
  $saved[$name] = [Environment]::GetEnvironmentVariable($name)
}
$cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
$releaseAsset = "a2p2_windows_$($cpu.ToLowerInvariant()).exe"
$expected = (Get-FileHash -LiteralPath $fixture -Algorithm SHA256).Hash.ToLowerInvariant()

function Invoke-WebRequest([switch]$UseBasicParsing, [uri]$Uri, $OutFile, [switch]$PassThru) {
  switch ($Uri.Segments[-1]) {
    $releaseAsset { Copy-Item -LiteralPath $fixture -Destination $OutFile }
    'SHA256SUMS' {
      $digest = if ($badHash) { '0' * 64 } else { $expected }
      Set-Content -LiteralPath $OutFile -Encoding ASCII -Value "$digest  $releaseAsset"
    }
    default { throw "unexpected download $Uri" }
  }
  $response = if ($PSVersionTable.PSEdition -eq 'Core') {
    [pscustomobject]@{ RequestMessage = [pscustomobject]@{ RequestUri = $Uri } }
  } else {
    [pscustomobject]@{ ResponseUri = $Uri }
  }
  [pscustomobject]@{ BaseResponse = $response }
}

function Assert-Refused($reason) {
  $failure = $null
  try { & $installer } catch { $failure = $_.Exception.Message }
  if (-not $failure -or $failure -notmatch $reason) {
    throw "expected refusal matching '$reason', got '$failure'"
  }
  if (Get-ChildItem -LiteralPath $env:A2P2_INSTALL_DIR -Force -Filter '.a2p2.*') {
    throw 'stage left after refusal'
  }
  Write-Host "PASS refused $reason"
}

function Assert-Installed {
  if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne $expected) {
    throw 'installed bytes differ'
  }
  & $target version --check-schema
  if ($LASTEXITCODE -ne 0 -or (Test-Path -LiteralPath $env:A2P2_HOME)) {
    throw 'version failed or created a home'
  }
}

Write-Host "Installer test, PowerShell $($PSVersionTable.PSVersion)"
New-Item -ItemType Directory -Path $root | Out-Null
try {
  $env:A2P2_HOME = Join-Path $root 'state'
  $env:A2P2_INSTALL_DIR = Join-Path $root 'app\bin'
  $env:A2P2_VERSION = $null
  $env:A2P2_VERIFY_ATTESTATION = $null
  $target = Join-Path $env:A2P2_INSTALL_DIR 'a2p2.exe'
  $badHash = $false
  & $installer
  Assert-Installed
  Write-Host 'PASS fresh install into missing directories with spaces'

  # A distinct prior file proves whether replacement took place.
  Remove-Item -LiteralPath $target
  Set-Content -LiteralPath $target -Encoding ASCII -Value 'previous'
  $before = (Get-FileHash -LiteralPath $target).Hash
  $env:A2P2_VERSION = 'v99.88.77'
  Assert-Refused 'expected a2p2 v99\.88\.77'
  $env:A2P2_VERSION = $null
  if ((Get-FileHash -LiteralPath $target).Hash -ne $before) { throw 'wrong version replaced previous file' }
  $badHash = $true
  Assert-Refused 'checksum mismatch'
  $badHash = $false
  New-Item -ItemType Directory -Path $env:A2P2_HOME | Out-Null
  Set-Content -LiteralPath (Join-Path $env:A2P2_HOME 'a2p2.db') -Value 'unreadable schema'
  Assert-Refused 'staged (binary|version check)'
  if ((Get-FileHash -LiteralPath $target).Hash -ne $before) { throw 'previous file changed' }
  Remove-Item -LiteralPath $env:A2P2_HOME -Recurse -Force
  # Windows must refuse replacement while the old executable is in use.
  $lock = [IO.File]::Open($target, 'Open', 'Read', 'Read')
  try { Assert-Refused 'could not replace' } finally { $lock.Dispose() }
  if ((Get-FileHash -LiteralPath $target).Hash -ne $before) { throw 'locked file changed' }
  & $installer
  Assert-Installed
  Write-Host 'PASS upgrade after failed attempts'
  # Local builds can report a non-tag such as dev. CI supplies a tag.
  if ((& $fixture version) -cmatch '^a2p2 (v[0-9]+\.[0-9]+\.[0-9]+[A-Za-z0-9._-]*)$') {
    $env:A2P2_VERSION = $Matches[1]
    & $installer
    Assert-Installed
    $env:A2P2_VERSION = $null
    Write-Host 'PASS matching pinned version'
  }

  Remove-Item -LiteralPath $target
  New-Item -ItemType Directory -Path $target | Out-Null
  Assert-Refused 'is a directory'
  if (Get-ChildItem -LiteralPath $target -Force) { throw 'copied into target directory' }
} finally {
  foreach ($name in $saved.Keys) {
    [Environment]::SetEnvironmentVariable($name, $saved[$name])
  }
  Remove-Item -LiteralPath $root -Recurse -Force
}
