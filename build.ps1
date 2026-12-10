#Requires -Version 5.1
<#
.SYNOPSIS
    Build Windshift on Windows: frontend (npm) + windshift.exe + cmd\ws\ws.exe.

.DESCRIPTION
    Windows counterpart of `make all` for machines without GNU Make.

    frontend/.npmrc sets engine-strict=true against the exact Node/npm pins in
    frontend/package.json, so a mismatched system Node hard-fails `npm ci`
    (EBADENGINE). When that happens this script provisions a portable Node of
    the pinned version once into %LOCALAPPDATA%\node-toolchain and uses it for
    the session; nothing global is modified.

    main.go embeds frontend/dist, so the frontend must build before the Go
    server binary.

.EXAMPLE
    pwsh -File build.ps1
.EXAMPLE
    pwsh -File build.ps1 -SkipFrontend   # Go binaries only
.EXAMPLE
    pwsh -File build.ps1 -Release        # strip symbols, like `make build`
#>
[CmdletBinding()]
param(
    [switch]$SkipFrontend,
    [switch]$Release
)

$ErrorActionPreference = 'Stop'
$Root = $PSScriptRoot

function Invoke-Native {
    param([string]$What, [string]$Exe, [string[]]$Arguments)
    Write-Host "==> $What"
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$What failed with exit code $LASTEXITCODE" }
}

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw 'Go toolchain not found in PATH. Install the version required by go.mod (see BUILD.md).'
}
go version

$pkg      = Get-Content (Join-Path $Root 'frontend/package.json') -Raw | ConvertFrom-Json
$nodeNeed = $pkg.engines.node
$npmNeed  = $pkg.engines.npm
$arch     = switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { 'x64' }
    'ARM64' { 'arm64' }
    default { throw "Unsupported architecture: $($env:PROCESSOR_ARCHITECTURE)" }
}

function Test-NodeMatchesPins {
    if (-not (Get-Command node -ErrorAction SilentlyContinue)) { return $false }
    if (-not (Get-Command npm -ErrorAction SilentlyContinue)) { return $false }
    return ((& node --version) -eq "v$nodeNeed") -and ((& npm --version) -eq $npmNeed)
}

Push-Location $Root
try {
    if (-not $SkipFrontend) {
        $frontend = Join-Path $Root 'frontend'
        if (Test-NodeMatchesPins) {
            Write-Host "==> System Node matches pins (v$nodeNeed / npm $npmNeed)"
        } else {
            $cacheDir    = Join-Path $env:LOCALAPPDATA 'node-toolchain'
            $portableDir = Join-Path $cacheDir "node-v$nodeNeed-win-$arch"
            if (-not (Test-Path (Join-Path $portableDir 'node.exe'))) {
                Write-Host "==> Provisioning portable Node v$nodeNeed into $portableDir"
                New-Item -ItemType Directory -Force -Path $cacheDir | Out-Null
                $zip  = Join-Path $cacheDir "node-v$nodeNeed-win-$arch.zip"
                $url  = "https://nodejs.org/dist/v$nodeNeed/node-v$nodeNeed-win-$arch.zip"
                [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
                $ProgressPreference = 'SilentlyContinue' # otherwise Invoke-WebRequest is minutes slower
                Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $zip
                Expand-Archive -Path $zip -DestinationPath $cacheDir -Force
            }
            $env:PATH = "$portableDir;$env:PATH"
            Write-Host "==> Using portable Node $(& node --version) / npm $(& npm --version)"
        }

        $lock   = Get-Item (Join-Path $frontend 'package-lock.json')
        $marker = Get-Item (Join-Path $frontend 'node_modules/.package-lock.json') -ErrorAction SilentlyContinue
        if (-not $marker -or $lock.LastWriteTimeUtc -gt $marker.LastWriteTimeUtc) {
            Push-Location $frontend
            try { Invoke-Native 'npm ci' 'npm' @('ci') } finally { Pop-Location }
        } else {
            Write-Host '==> npm ci skipped (node_modules matches package-lock.json)'
        }
        Push-Location $frontend
        try { Invoke-Native 'npm run build' 'npm' @('run', 'build') } finally { Pop-Location }
    }

    $goArgs = @('build')
    if ($Release) { $goArgs += @('-ldflags', '-s -w') }
    Invoke-Native 'go build windshift.exe' 'go' ($goArgs + @('-o', 'windshift.exe', '.'))
    Invoke-Native 'go build cmd\ws\ws.exe' 'go' ($goArgs + @('-o', (Join-Path $Root 'cmd/ws/ws.exe'), './cmd/ws'))

    Write-Host '==> Artifacts:'
    Get-Item (Join-Path $Root 'windshift.exe'), (Join-Path $Root 'cmd/ws/ws.exe') |
        ForEach-Object { '    {0}  {1:N1} MB' -f $_.FullName, ($_.Length / 1MB) }
} finally {
    Pop-Location
}