# Build the release and pack it as a portable zip to copy to another PC or server.
# Run from go/:  powershell -ExecutionPolicy Bypass -File package.ps1
#                powershell -ExecutionPolicy Bypass -File package.ps1 -skipBuild   (pack the exes already built)
#
# Output: go/dist/oxi2ohip-<version>.zip, which unzips to one folder:
#   oxi2ohip-ui.exe   desktop app (double-click)
#   oxi2ohip.exe      command line
#   mapping/          shared mapping files (a new hotel copies its mapping from another hotel)
#   docs/             OHIP specs + operation list read by the AI assistant, CLI contract
#   .env.example      template of a hotel's .env
#   INSTALL.txt       installation steps
# Never packed: .env, hotels/, runs/, tokens, licence files, testdata (guest data or secrets).
param([switch]$skipBuild)
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$repo = Split-Path $PSScriptRoot -Parent

if (-not $skipBuild) {
    # build.ps1 stops on the first failing step (build, vet, gofmt, tests) with exit 1
    & powershell -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot 'build.ps1') -ui
    if ($LASTEXITCODE -ne 0) { Write-Host 'FAILED: build'; exit 1 }
}

$ui = Join-Path $PSScriptRoot 'build/bin/oxi2ohip-ui.exe'
$cli = Join-Path $PSScriptRoot 'bin/oxi2ohip.exe'
foreach ($f in @($ui, $cli)) {
    if (-not (Test-Path $f)) { Write-Host "FAILED: missing $f (run without -skipBuild)"; exit 1 }
}

$version = git describe --tags --always --dirty 2>$null
if (-not $version) { $version = 'dev' }
$name = "oxi2ohip-$version"
$dist = Join-Path $PSScriptRoot 'dist'
$stage = Join-Path $dist $name
$zip = Join-Path $dist "$name.zip"
if (Test-Path $stage) { Remove-Item $stage -Recurse -Force }
if (Test-Path $zip) { Remove-Item $zip -Force }
New-Item -ItemType Directory -Path $stage | Out-Null

Write-Host "==> staging $name"
# A freshly built exe can stay locked for a while (antivirus scan): retry before giving up.
foreach ($f in @($ui, $cli)) {
    for ($i = 1; ; $i++) {
        try { Copy-Item $f $stage -ErrorAction Stop; break }
        catch {
            if ($i -ge 12) { Write-Host "FAILED: cannot copy $f ($_)"; exit 1 }
            Write-Host "    $([IO.Path]::GetFileName($f)) is locked, retrying in 5 s"
            Start-Sleep -Seconds 5
        }
    }
}
# The app finds its working folder by the mapping/ folder next to the exe (ui.FindRoot).
Copy-Item (Join-Path $repo 'mapping') (Join-Path $stage 'mapping') -Recurse
New-Item -ItemType Directory -Path (Join-Path $stage 'docs') | Out-Null
Copy-Item (Join-Path $repo 'docs/ohip-specs') (Join-Path $stage 'docs/ohip-specs') -Recurse
foreach ($d in @('ohip-operations.md', 'cli-contract.md')) {
    Copy-Item (Join-Path $repo "docs/$d") (Join-Path $stage 'docs')
}
Copy-Item (Join-Path $repo '.env.example') $stage
New-Item -ItemType Directory -Path (Join-Path $stage 'hotels') | Out-Null
Copy-Item (Join-Path $PSScriptRoot 'INSTALL.txt') $stage
Set-Content -Path (Join-Path $stage 'VERSION.txt') -Value "$version  built $(Get-Date -Format 'yyyy-MM-dd HH:mm')"

# Guard: nothing secret may slip into the package.
$bad = Get-ChildItem $stage -Recurse -Force -File | Where-Object {
    $_.Name -eq '.env' -or $_.Name -like 'license.key' -or $_.Name -like 'tokens*.csv' -or $_.Extension -eq '.db'
}
if ($bad) { $bad | ForEach-Object { Write-Host "FAILED: secret file staged: $($_.FullName)" }; exit 1 }

Write-Host "==> zipping $zip"
Compress-Archive -Path $stage -DestinationPath $zip -CompressionLevel Optimal
Write-Host ("OK  {0}  ({1:N1} MB)" -f $zip, ((Get-Item $zip).Length / 1MB))
