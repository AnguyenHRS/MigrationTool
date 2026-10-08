# Build, vet, format-check and test the Go implementation, then build bin/oxi2ohip.exe.
# Run from go/:  powershell -File build.ps1
# Stops at the first failing step with a non-zero exit code.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$env:CGO_ENABLED = '0'  # pure Go only (modernc.org/sqlite), no C compiler needed

function Step($name, [scriptblock]$cmd) {
    Write-Host "==> $name"
    & $cmd
    if ($LASTEXITCODE -ne 0) { Write-Host "FAILED: $name"; exit 1 }
}

Step 'go build' { go build ./... }
Step 'go vet' { go vet ./... }
Step 'gofmt' {
    $unformatted = gofmt -l .
    if ($unformatted) { $unformatted | Write-Host; $global:LASTEXITCODE = 1 }
}
Step 'go test' { go test ./... }

$version = git describe --tags --always --dirty 2>$null
if (-not $version) { $version = 'dev' }
Step "build bin/oxi2ohip.exe ($version)" {
    go build -ldflags "-X main.version=$version" -o bin/oxi2ohip.exe ./cmd/oxi2ohip
}
Write-Host 'OK'
