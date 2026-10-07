# oxi2ohip - one-time setup for Windows (PowerShell 5.1 or 7)
#
# Run from the repository root, in a normal (non-admin) PowerShell window:
#   Set-ExecutionPolicy -Scope Process Bypass
#   .\setup.ps1 -Source "D:\HRSMigration\AmariPRD"
#
# What it does (each step is skipped if already done):
#   1. Installs Git, Go and Claude Code if missing (winget / official installer)
#   2. Installs oapi-codegen
#   3. Copies the 44 mapping files from the original tool
#   4. Exports masked test cases from the original data.db (read-only)
#   5. Initialises the Go module, .env and git repository
#   6. Prints a verification summary

param(
    [string]$Source = "D:\HRSMigration\AmariPRD",
    [int]$Profiles = 40,
    [int]$Reservations = 40,
    [switch]$Anonymize,
    [switch]$SkipInstall
)

$ErrorActionPreference = "Stop"
$Root = $PSScriptRoot
Set-Location $Root

function Step($text) { Write-Host "`n==> $text" -ForegroundColor Cyan }
function Ok($text)   { Write-Host "    OK  $text" -ForegroundColor Green }
function Warn($text) { Write-Host "    !!  $text" -ForegroundColor Yellow }
function Has($cmd)   { return [bool](Get-Command $cmd -ErrorAction SilentlyContinue) }
function Refresh-Path {
    $env:Path = [Environment]::GetEnvironmentVariable("Path", "Machine") + ";" +
                [Environment]::GetEnvironmentVariable("Path", "User") + ";" +
                "$env:USERPROFILE\go\bin;$env:USERPROFILE\.local\bin"
}

# ---------------------------------------------------------------- 1. tools
if (-not $SkipInstall) {
    Step "Checking prerequisites"
    if (-not (Has "winget")) { throw "winget not found. Install 'App Installer' from the Microsoft Store, then re-run." }

    if (-not (Has "git")) { winget install --id Git.Git -e --accept-source-agreements --accept-package-agreements; Refresh-Path }
    if (Has "git") { Ok (git --version) } else { Warn "Git still not on PATH - open a new PowerShell window and re-run" }

    if (-not (Has "go")) { winget install --id GoLang.Go -e --accept-source-agreements --accept-package-agreements; Refresh-Path }
    if (Has "go") { Ok (go version) } else { throw "Go not on PATH - open a new PowerShell window and re-run" }

    if (-not (Has "claude")) {
        Write-Host "    Installing Claude Code..."
        Invoke-RestMethod https://claude.ai/install.ps1 | Invoke-Expression
        Refresh-Path
    }
    if (Has "claude") { Ok ("Claude Code " + (claude --version)) } else { Warn "Claude Code installed but not on PATH yet - open a new window later" }

    Step "Installing oapi-codegen"
    if (-not (Has "oapi-codegen")) {
        go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest
        Refresh-Path
    }
    if (Has "oapi-codegen") { Ok "oapi-codegen installed" } else { Warn "oapi-codegen not on PATH: add $env:USERPROFILE\go\bin to PATH" }
}

# ---------------------------------------------------------------- 2. python
# "python" can be the Microsoft Store alias stub, which exists on PATH but is not Python.
# So run each candidate and keep the first that really reports Python 3.11 or newer.
$Python = $null
foreach ($p in @("py", "python", "python3")) {
    if (-not (Has $p)) { continue }
    try { $v = (& $p --version 2>&1 | Out-String) } catch { continue }
    if ($LASTEXITCODE -eq 0 -and $v -match "Python 3\.(\d+)" -and [int]$Matches[1] -ge 11) {
        $Python = $p; Ok "Using $p ($($v.Trim()))"; break
    }
}
if (-not $Python) {
    Warn "No real Python 3.11+ found (the 'python' command may be the Microsoft Store alias)."
    Warn "Install it with: winget install --id Python.Python.3.12 -e   then open a new window and re-run."
}

# ---------------------------------------------------------------- 3. mapping
Step "Copying mapping files"
$MapSrc = Join-Path $Source "mapping\fidelio.5.0"
if (Test-Path $MapSrc) {
    Copy-Item "$MapSrc\*.json" (Join-Path $Root "mapping") -Force
    Ok ("{0} mapping files copied" -f (Get-ChildItem "$Root\mapping\*.json").Count)
} else { Warn "Not found: $MapSrc" }

# ---------------------------------------------------------------- 4. test data
Step "Exporting masked test cases from the original data.db"
$Db = Join-Path $Source "data\data.db"
if ($Python -and (Test-Path $Db)) {
    if (Test-Path "$Root\testdata\samples") {
        Ok "testdata\samples already exists - skipped (delete it to re-export)"
    } else {
        $exportArgs = @("tools\export_golden.py", "--db", $Db, "--out", "testdata",
                        "--profiles", $Profiles, "--reservations", $Reservations)
        if ($Anonymize) { $exportArgs += "--anonymize" }
        & $Python @exportArgs
        if ($LASTEXITCODE -ne 0) { throw "export_golden.py failed" }
        Ok "test cases written to testdata\"
    }
} else { Warn "Skipped (no Python or no $Db)" }

# ---------------------------------------------------------------- 5. go module, .env, git
Step "Initialising the Go module"
Push-Location "$Root\go"
if (-not (Test-Path "go.mod")) { go mod init oxi2ohip; go get modernc.org/sqlite@latest }
Pop-Location
Ok "go\go.mod ready"

Step "Creating .env from .env.example"
if (-not (Test-Path "$Root\.env")) { Copy-Item "$Root\.env.example" "$Root\.env"; Warn "Fill in .env with your UAT OHIP credentials before phase 1" }
else { Ok ".env already exists" }

Step "Initialising git"
if (-not (Test-Path "$Root\.git")) {
    git init -b main | Out-Null
    git add . | Out-Null
    git commit -m "Project skeleton, docs, mapping and masked test data" | Out-Null
    Ok "first commit created"
} else { Ok "git repository already exists" }

# ---------------------------------------------------------------- 6. summary
Step "Summary"
"{0,-22} {1}" -f "Go", $(if (Has "go") { go version } else { "MISSING" })
"{0,-22} {1}" -f "Git", $(if (Has "git") { git --version } else { "MISSING" })
"{0,-22} {1}" -f "Claude Code", $(if (Has "claude") { claude --version } else { "open a new window" })
"{0,-22} {1}" -f "oapi-codegen", $(if (Has "oapi-codegen") { "ok" } else { "MISSING" })
"{0,-22} {1}" -f "Mapping files", (Get-ChildItem "$Root\mapping\*.json" -ErrorAction SilentlyContinue).Count
"{0,-22} {1}" -f "Profile samples", (Get-ChildItem "$Root\testdata\samples\profile\*.xml" -ErrorAction SilentlyContinue).Count
"{0,-22} {1}" -f "Reservation samples", (Get-ChildItem "$Root\testdata\samples\reservation\*.xml" -ErrorAction SilentlyContinue).Count
Write-Host "`nNext: open a NEW PowerShell window, cd $Root, run 'claude', then type /phase go 0" -ForegroundColor Cyan
