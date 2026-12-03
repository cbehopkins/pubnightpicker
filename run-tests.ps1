# Run-Tests.ps1
# 
# Consolidated test runner for PubNightPicker
# 
# Usage:
#   ./run-tests.ps1                                   # Run integration and Go tests (default)
#   ./run-tests.ps1 -Integration                      # Run integration tests
#   ./run-tests.ps1 -Unit                             # Run Python unit tests
#   ./run-tests.ps1 -Node                             # Run Node/React unit tests (vitest)
#   ./run-tests.ps1 -Go                               # Format check, vet and race-test all Go modules
#   ./run-tests.ps1 -E2E                              # Run E2E tests
#   ./run-tests.ps1 -Tox                              # Run tox (full test suite + linting)
#   ./run-tests.ps1 -Black                            # Run black linting only
#   ./run-tests.ps1 -Typecheck                        # Run React TypeScript typecheck
#   ./run-tests.ps1 -Lint                             # Run React ESLint (rules-of-hooks etc.)
#   ./run-tests.ps1 -Govulncheck                      # Scan last_orders for Go vulnerabilities
#   ./run-tests.ps1 -Staticcheck                      # Run Staticcheck on last_orders
#   ./run-tests.ps1 -NpmAudit                         # Scan React and E2E npm dependencies
#   ./run-tests.ps1 -All                              # Run all test suites
#   ./run-tests.ps1 -Integration -VerboseOutput      # Integration with verbose output
#   ./run-tests.ps1 -Integration -k test_chat         # Forward pytest args (integration only)
#

param(
    [switch]$Unit,
    [switch]$Integration,
    [switch]$E2E,
    [switch]$Node,
    [switch]$Go,
    [switch]$Tox,
    [switch]$Black,
    [switch]$Typecheck,
    [switch]$Lint,
    [switch]$Govulncheck,
    [switch]$Staticcheck,
    [switch]$NpmAudit,
    [switch]$All,
    [switch]$VerboseOutput,
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$PytestArgs
)

$ErrorActionPreference = "Stop"

# Resolve workspace root
$WorkspaceRoot = $PSScriptRoot
$FirebaseSubDir = Join-Path $WorkspaceRoot "firebase_sub"
$E2EDir = Join-Path $WorkspaceRoot "e2e"
$ReactDir = Join-Path $WorkspaceRoot "react"
$GoModules = @("cellar", "durable_email", "email_clients", "last_orders")
$LastOrdersDir = Join-Path $WorkspaceRoot "last_orders"

# Default to Integration if no suite specified
if (-not $Unit -and -not $Integration -and -not $E2E -and -not $Node -and -not $Go -and -not $Tox -and -not $Black -and -not $Typecheck -and -not $Lint -and -not $Govulncheck -and -not $Staticcheck -and -not $NpmAudit -and -not $All) {
    $Integration = $true
    $Go = $true
}

# If All is specified, run all suites
if ($All) {
    $Unit = $true
    $Integration = $true
    $E2E = $true
    $Node = $true
    $Go = $true
    $Tox = $true
    $Black = $true
    $Typecheck = $true
    $Lint = $true
    $Govulncheck = $true
    $Staticcheck = $true
    $NpmAudit = $true
}

$FailedSuites = @()

if ($Go) {
    foreach ($module in $GoModules) {
        Write-Host "`n=== Running Go Tests ($module) ===" -ForegroundColor Cyan

        Push-Location (Join-Path $WorkspaceRoot $module)
        try {
            Write-Host "[Runner] Checking Go formatting..." -ForegroundColor Gray
            $goRoot = & go env GOROOT
            if ($LASTEXITCODE -ne 0 -or -not $goRoot) {
                throw "Unable to resolve the selected Go toolchain"
            }
            $gofmt = Join-Path $goRoot "bin/gofmt.exe"
            $unformattedFiles = & $gofmt -l .
            if ($LASTEXITCODE -ne 0) {
                $FailedSuites += "Go Formatting ($module)"
                Write-Host "[FAILED] Go formatting check ($module) FAILED" -ForegroundColor Red
            }
            elseif ($unformattedFiles) {
                $FailedSuites += "Go Formatting ($module)"
                Write-Host "[FAILED] Unformatted Go files ($module):" -ForegroundColor Red
                $unformattedFiles | ForEach-Object { Write-Host "  $_" -ForegroundColor Red }
            }
            else {
                Write-Host "[OK] Go formatting ($module) PASSED" -ForegroundColor Green
            }

            Write-Host "[Runner] Command: go vet ./..." -ForegroundColor Gray
            & go vet ./...
            if ($LASTEXITCODE -ne 0) {
                $FailedSuites += "Go Vet ($module)"
                Write-Host "[FAILED] Go vet ($module) FAILED" -ForegroundColor Red
            }
            else {
                Write-Host "[OK] Go vet ($module) PASSED" -ForegroundColor Green
            }

            $cmd = @("go", "test", "-race", "./...")
            if ($VerboseOutput) {
                $cmd += "-v"
            }

            Write-Host "[Runner] Command: $($cmd -join ' ')" -ForegroundColor Gray
            & $cmd[0] $cmd[1..($cmd.Length - 1)]

            if ($LASTEXITCODE -ne 0) {
                $FailedSuites += "Go Tests ($module)"
                Write-Host "[FAILED] Go tests ($module) FAILED" -ForegroundColor Red
            }
            else {
                Write-Host "[OK] Go tests ($module) PASSED" -ForegroundColor Green
            }
        }
        catch {
            $FailedSuites += "Go Tests ($module)"
            Write-Host "[FAILED] Go tests ($module): $_" -ForegroundColor Red
        }
        finally {
            Pop-Location
        }
    }
}

# ======================
# Go Vulnerability Scan
# ======================
if ($Govulncheck) {
    Write-Host "`n=== Running last_orders Vulnerability Scan ===" -ForegroundColor Cyan

    if (-not (Get-Command govulncheck -ErrorAction SilentlyContinue)) {
        $FailedSuites += "Go Vulnerability Scan"
        Write-Host "[FAILED] govulncheck not found. Install it with: go install golang.org/x/vuln/cmd/govulncheck@v1.8.0" -ForegroundColor Red
    }
    else {
        Push-Location $LastOrdersDir
        try {
            Write-Host "[Runner] Command: govulncheck ./..." -ForegroundColor Gray
            & govulncheck ./...

            if ($LASTEXITCODE -ne 0) {
                $FailedSuites += "Go Vulnerability Scan"
                Write-Host "[FAILED] Go vulnerability scan FAILED" -ForegroundColor Red
            }
            else {
                Write-Host "[OK] Go vulnerability scan PASSED" -ForegroundColor Green
            }
        }
        finally {
            Pop-Location
        }
    }
}

# ======================
# Go Staticcheck
# ======================
if ($Staticcheck) {
    Write-Host "`n=== Running last_orders Staticcheck ===" -ForegroundColor Cyan

    if (-not (Get-Command staticcheck -ErrorAction SilentlyContinue)) {
        $FailedSuites += "Go Staticcheck"
        Write-Host "[FAILED] staticcheck not found. See last_orders/README.md for installation instructions." -ForegroundColor Red
    }
    else {
        Push-Location $LastOrdersDir
        try {
            Write-Host "[Runner] Command: staticcheck ./..." -ForegroundColor Gray
            & staticcheck ./...

            if ($LASTEXITCODE -ne 0) {
                $FailedSuites += "Go Staticcheck"
                Write-Host "[FAILED] Staticcheck FAILED" -ForegroundColor Red
            }
            else {
                Write-Host "[OK] Staticcheck PASSED" -ForegroundColor Green
            }
        }
        finally {
            Pop-Location
        }
    }
}

# ======================
# npm Vulnerability Scan
# ======================
if ($NpmAudit) {
    $npmCommand = Get-Command npm -ErrorAction SilentlyContinue
    $npmProjects = @(
        @{ Name = "React"; Directory = $ReactDir },
        @{ Name = "E2E"; Directory = $E2EDir }
    )

    foreach ($project in $npmProjects) {
        Write-Host "`n=== Running $($project.Name) npm Vulnerability Scan ===" -ForegroundColor Cyan

        if (-not $npmCommand) {
            $FailedSuites += "$($project.Name) npm Vulnerability Scan"
            Write-Host "[FAILED] npm not found; cannot run $($project.Name) vulnerability scan" -ForegroundColor Red
            continue
        }

        Push-Location $project.Directory
        try {
            Write-Host "[Runner] Command: npm audit" -ForegroundColor Gray
            & npm audit

            if ($LASTEXITCODE -ne 0) {
                $FailedSuites += "$($project.Name) npm Vulnerability Scan"
                Write-Host "[FAILED] $($project.Name) npm vulnerability scan FAILED" -ForegroundColor Red
            }
            else {
                Write-Host "[OK] $($project.Name) npm vulnerability scan PASSED" -ForegroundColor Green
            }
        }
        finally {
            Pop-Location
        }
    }
}

# ======================
# Unit Tests
# ======================
if ($Unit) {
    Write-Host "`n=== Running Unit Tests ===" -ForegroundColor Cyan
    
    Push-Location $FirebaseSubDir
    try {
        $cmd = @("poetry", "run", "pytest", "-m", "not integration", "--tb=short")
        if ($VerboseOutput) {
            $cmd += "-v"
        }
        
        Write-Host "[Runner] Command: $($cmd -join ' ')" -ForegroundColor Gray
        & $cmd[0] $cmd[1..($cmd.Length - 1)]
        
        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "Unit Tests"
            Write-Host "[FAILED] Unit tests FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] Unit tests PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }

}

# ======================
# Integration Tests
# ======================
if ($Integration) {
    Write-Host "`n=== Running Integration Tests ===" -ForegroundColor Cyan
    
    Push-Location $FirebaseSubDir
    try {
        $cmd = @("poetry", "run", "python", "..\\run_integration_tests.py")
        
        # Forward any additional pytest args
        if ($PytestArgs.Count -gt 0) {
            $cmd += $PytestArgs
        }
        
        Write-Host "[Runner] Command: $($cmd -join ' ')" -ForegroundColor Gray
        & $cmd[0] $cmd[1..($cmd.Length - 1)]
        
        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "Integration Tests"
            Write-Host "[FAILED] Integration tests FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] Integration tests PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }
}

# ======================
# E2E Tests
# ======================
if ($E2E) {
    Write-Host "`n=== Running E2E Tests ===" -ForegroundColor Cyan
    
    # First ensure Node dependencies are installed
    Write-Host "[Runner] Ensuring Node dependencies..." -ForegroundColor Gray
    Push-Location $E2EDir
    try {
        # Install dependencies if not already installed
        if (-not (Test-Path (Join-Path $E2EDir "node_modules"))) {
            Write-Host "[Runner] Installing npm dependencies..."
            & npm ci
            if ($LASTEXITCODE -ne 0) {
                Write-Host "[Runner] npm install failed" -ForegroundColor Red
                $FailedSuites += "E2E Tests (npm install)"
            }
        }
    }
    finally {
        Pop-Location
    }

    # Run browser journeys against fresh Auth/Firestore emulators.
    Push-Location $E2EDir
    try {
        Write-Host "[Runner] Starting Cucumber/Playwright browser journeys..." -ForegroundColor Gray
        & python run_gherkin_e2e.py

        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "Cucumber/Playwright Browser Journeys"
            Write-Host "[FAILED] Browser journeys FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] Browser journeys PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }
}

# ======================
# Node/React Unit Tests
# ======================
if ($Node) {
    Write-Host "`n=== Running Node/React Unit Tests ===" -ForegroundColor Cyan
    
    Push-Location $ReactDir
    try {
        # Ensure dependencies are installed
        if (-not (Test-Path (Join-Path $ReactDir "node_modules"))) {
            Write-Host "[Runner] Installing npm dependencies..."
            & npm install
            if ($LASTEXITCODE -ne 0) {
                Write-Host "[FAILED] npm install failed" -ForegroundColor Red
                $FailedSuites += "Node Unit Tests (npm install)"
            }
        }
        
        $cmd = @("npm", "test", "--", "--run")
        if ($VerboseOutput) {
            $cmd += "--reporter=verbose"
        }
        
        Write-Host "[Runner] Command: $($cmd -join ' ')" -ForegroundColor Gray
        & $cmd[0] $cmd[1..($cmd.Length - 1)]
        
        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "Node Unit Tests"
            Write-Host "[FAILED] Node unit tests FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] Node unit tests PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }
}

# ======================
# React Typecheck
# ======================
if ($Typecheck) {
    Write-Host "`n=== Running React TypeScript Typecheck ===" -ForegroundColor Cyan

    Push-Location $ReactDir
    try {
        & npm run typecheck

        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "React Typecheck"
            Write-Host "[FAILED] React typecheck FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] React typecheck PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }
}

# ======================
# React ESLint (rules-of-hooks)
# ======================
if ($Lint) {
    Write-Host "`n=== Running React ESLint ==" -ForegroundColor Cyan

    Push-Location $ReactDir
    try {
        & npm run lint

        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "React Lint"
            Write-Host "[FAILED] React lint FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] React lint PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }
}

# ======================
# Tox Tests (py312 + integration)
# ======================
if ($Tox) {
    Write-Host "`n=== Running Tox (py312 environment) ===" -ForegroundColor Cyan
    
    Push-Location $FirebaseSubDir
    try {
        $cmd = @("poetry", "run", "tox", "-e", "py312")
        if ($VerboseOutput) {
            $cmd += "-v"
        }
        
        Write-Host "[Runner] Command: $($cmd -join ' ')" -ForegroundColor Gray
        & $cmd[0] $cmd[1..($cmd.Length - 1)]
        
        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "Tox (py312)"
            Write-Host "[FAILED] Tox tests FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] Tox tests PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }
}

# ======================
# Black Linting
# ======================
if ($Black) {
    Write-Host "`n=== Running Black Linting ===" -ForegroundColor Cyan
    
    Push-Location $FirebaseSubDir
    try {
        $cmd = @("poetry", "run", "tox", "-e", "black")
        
        Write-Host "[Runner] Command: $($cmd -join ' ')" -ForegroundColor Gray
        & $cmd[0] $cmd[1..($cmd.Length - 1)]
        
        if ($LASTEXITCODE -ne 0) {
            $FailedSuites += "Black Linting"
            Write-Host "[FAILED] Black linting FAILED" -ForegroundColor Red
        }
        else {
            Write-Host "[OK] Black linting PASSED" -ForegroundColor Green
        }
    }
    finally {
        Pop-Location
    }
}

# ======================
# Summary
# ======================
Write-Host "`n=== Test Summary ===" -ForegroundColor Cyan

if ($FailedSuites.Count -eq 0) {
    Write-Host "[OK] All test suites PASSED" -ForegroundColor Green
    exit 0
}
else {
    Write-Host "[FAILED] Failed suites:" -ForegroundColor Red
    foreach ($suite in $FailedSuites) {
        Write-Host "  - $suite" -ForegroundColor Red
    }
    exit 1
}
