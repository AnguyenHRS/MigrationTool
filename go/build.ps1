# Build, vet, format-check and test the Go implementation, then build bin/oxi2ohip.exe.
# Run from go/:  powershell -File build.ps1        (CLI)
#                powershell -File build.ps1 -ui    (also the desktop app, build/bin/oxi2ohip-ui.exe;
#                                                   needs the Wails CLI and Node, see README)
# Stops at the first failing step with a non-zero exit code.
param([switch]$ui)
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
    # core.autocrlf checks files out with CRLF, which gofmt -l lists; only a file that still
    # differs once its line endings are LF is really unformatted.
    # (A temp file, not a pipe: PowerShell re-encodes non-ASCII text it pipes to gofmt.)
    $tmp = Join-Path ([IO.Path]::GetTempPath()) 'oxi2ohip-gofmt-check.go'
    $unformatted = gofmt -l . | Where-Object {
        $bytes = [IO.File]::ReadAllBytes((Resolve-Path $_))
        $text = [Text.Encoding]::UTF8.GetString($bytes) -replace "`r`n", "`n"
        [IO.File]::WriteAllText($tmp, $text, (New-Object Text.UTF8Encoding $false))
        [bool](gofmt -l $tmp)
    }
    Remove-Item $tmp -ErrorAction SilentlyContinue
    if ($unformatted) { $unformatted | Write-Host; $global:LASTEXITCODE = 1 } else { $global:LASTEXITCODE = 0 }
}
Step 'go test' { go test ./... }

$version = git describe --tags --always --dirty 2>$null
if (-not $version) { $version = 'dev' }
Step "build bin/oxi2ohip.exe ($version)" {
    go build -ldflags "-X oxi2ohip/internal/cli.version=$version" -o bin/oxi2ohip.exe ./cmd/oxi2ohip
}
if ($ui) {
    # wails runs `npm ci` and `npm run build` (frontend/), regenerates the bindings and embeds
    # frontend/dist into one exe.
    Step "build build/bin/oxi2ohip-ui.exe ($version)" {
        wails build -clean -ldflags "-X oxi2ohip/internal/cli.version=$version"
    }
}
Write-Host 'OK'
