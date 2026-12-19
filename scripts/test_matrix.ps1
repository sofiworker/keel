param(
    [switch]$CrossOnly,
    [switch]$SkipAdapters,
    [switch]$SkipCross,
    [switch]$WithIntegration,
    [switch]$FailOnSkip
)

$ErrorActionPreference = "Stop"

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$adapters = @("otel", "prometheus", "otlp", "otelprometheus")
$crossTargets = @(
    @{ GOOS = "linux"; GOARCH = "amd64" },
    @{ GOOS = "linux"; GOARCH = "arm64" },
    @{ GOOS = "darwin"; GOARCH = "amd64" },
    @{ GOOS = "darwin"; GOARCH = "arm64" },
    @{ GOOS = "windows"; GOARCH = "amd64" },
    @{ GOOS = "windows"; GOARCH = "arm64" },
    @{ GOOS = "freebsd"; GOARCH = "amd64" },
    @{ GOOS = "freebsd"; GOARCH = "arm64" },
    @{ GOOS = "openbsd"; GOARCH = "amd64" },
    @{ GOOS = "openbsd"; GOARCH = "arm64" },
    @{ GOOS = "netbsd"; GOARCH = "amd64" },
    @{ GOOS = "netbsd"; GOARCH = "arm64" },
    @{ GOOS = "dragonfly"; GOARCH = "amd64" }
)

function Invoke-Step {
    param(
        [string]$Label,
        [scriptblock]$Action
    )
    Write-Host "==> $Label" -ForegroundColor Cyan
    & $Action
    if ($LASTEXITCODE -ne 0) {
        throw "Step failed (exit $LASTEXITCODE): $Label"
    }
}

Push-Location $repoRoot
try {
    if (-not $CrossOnly) {
        $testArgs = @("test", "-json")
        if ($WithIntegration) {
            $testArgs += "-tags=integration"
        }
        $testArgs += "./..."

        $tmpJson = Join-Path ([System.IO.Path]::GetTempPath()) "keel-root-test-$([guid]::NewGuid().ToString('N')).jsonl"
        try {
            Invoke-Step "root: go mod tidy -diff" { go mod tidy -diff }
            Invoke-Step "root: go vet ./..." { go vet ./... }
            Write-Host "==> root: go $($testArgs -join ' ')" -ForegroundColor Cyan
            $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
            $jsonLines = & go @testArgs
            $testExit = $LASTEXITCODE
            [System.IO.File]::WriteAllLines($tmpJson, [string[]]$jsonLines, $utf8NoBom)

            $skipArgs = @("run", "./scripts/checkskips", "-input", $tmpJson)
            if ($FailOnSkip) {
                $skipArgs += "-fail-on-skip"
            }
            & go @skipArgs
            $skipExit = $LASTEXITCODE

            if ($testExit -ne 0) {
                throw "Step failed (exit $testExit): root go test"
            }
            if ($skipExit -ne 0) {
                throw "Step failed (exit $skipExit): root skip check"
            }
        }
        finally {
            if (Test-Path $tmpJson) {
                Remove-Item $tmpJson -Force -ErrorAction SilentlyContinue
            }
        }

        if (-not $SkipAdapters) {
            foreach ($adapter in $adapters) {
                Push-Location (Join-Path $repoRoot "otel/adapters/$adapter")
                try {
                    Invoke-Step "adapter ${adapter}: go mod tidy -diff" { go mod tidy -diff }
                    Invoke-Step "adapter ${adapter}: go vet ./..." { go vet ./... }
                    Invoke-Step "adapter ${adapter}: go test ./..." { go test ./... }
                }
                finally {
                    Pop-Location
                }
            }
        }
    }

    if (-not $SkipCross) {
        $origGOOS = $env:GOOS
        $origGOARCH = $env:GOARCH
        $origCGO = $env:CGO_ENABLED
        $failedTargets = @()
        try {
            foreach ($t in $crossTargets) {
                $label = "$($t.GOOS)/$($t.GOARCH)"
                $env:GOOS = $t.GOOS
                $env:GOARCH = $t.GOARCH
                $env:CGO_ENABLED = "0"

                Write-Host "==> cross-compile ${label}: go vet -tags=integration ./..." -ForegroundColor Cyan
                go vet -tags=integration ./...
                if ($LASTEXITCODE -ne 0) {
                    $failedTargets += "${label} (vet)"
                    continue
                }

                Write-Host "==> cross-compile ${label}: go build ./..." -ForegroundColor Cyan
                go build ./...
                if ($LASTEXITCODE -ne 0) {
                    $failedTargets += "${label} (build)"
                    continue
                }
            }
        }
        finally {
            if ($null -eq $origGOOS) { Remove-Item Env:GOOS -ErrorAction SilentlyContinue } else { $env:GOOS = $origGOOS }
            if ($null -eq $origGOARCH) { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue } else { $env:GOARCH = $origGOARCH }
            if ($null -eq $origCGO) { Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue } else { $env:CGO_ENABLED = $origCGO }
        }

        if ($failedTargets.Count -gt 0) {
            throw "Cross-compile failures: $($failedTargets -join ', ')"
        }
    }

    Write-Host "Matrix checks completed successfully." -ForegroundColor Green
}
finally {
    Pop-Location
}
