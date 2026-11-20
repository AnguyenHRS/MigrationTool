# Build the licence generator (phase 30b): bin/licgen.exe (CLI) and bin/licgen-gui.exe (window).
# For the licence issuer only; never ship these with the tool. Run from licgen/:
#   powershell -File build.ps1
# Then, once:  bin\licgen.exe keygen    (the key folder is %USERPROFILE%\.v5oc-license)
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$env:CGO_ENABLED = '0'

function Step($name, [scriptblock]$cmd) {
    Write-Host "==> $name"
    & $cmd
    if ($LASTEXITCODE -ne 0) { Write-Host "FAILED: $name"; exit 1 }
}

Step 'go vet' { go vet ./... }
Step 'go test' { go test ./... }
Step 'build bin/licgen.exe' { go build -o bin/licgen.exe ./cmd/licgen }
# The page is plain HTML embedded in the exe, so no Wails CLI or npm step is needed.
Step 'build bin/licgen-gui.exe' {
    go build -tags desktop,production -ldflags '-H windowsgui -s -w' -o bin/licgen-gui.exe ./cmd/licgen-gui
}
Write-Host 'OK'
