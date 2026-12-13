# Build the same standalone executable used by the Windows package.
$ErrorActionPreference = 'Stop'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
$dist = Join-Path $PSScriptRoot 'dist'
$exe = Join-Path $dist 'VidHutchLauncher.exe'
[System.IO.Directory]::CreateDirectory($dist) | Out-Null
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    go test -count=1 ./launcher/...
    if ($LASTEXITCODE) { throw 'Launcher tests failed.' }
    go build -trimpath -buildvcs=false -ldflags '-s -w -H=windowsgui -buildid=' -o $exe ./launcher
    if ($LASTEXITCODE -or (Get-Item -LiteralPath $exe).Length -eq 0) {
        throw 'The launcher executable was not built.'
    }
} finally {
    Pop-Location
}
