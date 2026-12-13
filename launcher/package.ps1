param(
    [Parameter(Mandatory)]
    [ValidatePattern('^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$')]
    [string] $Tag
)

$ErrorActionPreference = 'Stop'
& (Join-Path $PSScriptRoot 'build.ps1')
$dist = Join-Path $PSScriptRoot 'dist'
$zipPath = Join-Path $dist "vidhutch-launcher-$Tag-windows-amd64.zip"
$stream = [IO.File]::Open($zipPath, [IO.FileMode]::Create)
try {
    $archive = [IO.Compression.ZipArchive]::new($stream, [IO.Compression.ZipArchiveMode]::Create)
    try {
        # Fixed ordering, timestamps and attributes keep retries byte-identical.
        foreach ($file in @((Join-Path $dist 'VidHutchLauncher.exe'), (Join-Path $PSScriptRoot 'README.md'))) {
            $entry = $archive.CreateEntry([IO.Path]::GetFileName($file))
            $entry.LastWriteTime = [DateTimeOffset]::new(2000, 1, 1, 0, 0, 0, [TimeSpan]::Zero)
            $entry.ExternalAttributes = 0
            $dest = $entry.Open()
            try {
                $bytes = [IO.File]::ReadAllBytes($file)
                if (!$bytes.Length) { throw "Empty release input $file" }
                $dest.Write($bytes, 0, $bytes.Length)
            } finally {
                $dest.Dispose()
            }
        }
    } finally {
        $archive.Dispose()
    }
} finally {
    $stream.Dispose()
}

# Exercise the extracted windowsgui binary, including both embedded languages.
$checkDir = [IO.Directory]::CreateTempSubdirectory('vidhutch-').FullName
$exe = Join-Path $checkDir 'VidHutchLauncher.exe'
$guide = Join-Path $checkDir 'README.md'
try {
    [IO.Compression.ZipFile]::ExtractToDirectory($zipPath, $checkDir)
    if ((Get-Item -LiteralPath $guide).Length -eq 0) { throw 'Empty setup guide.' }
    $result = Start-Process -FilePath $exe -ArgumentList '--self-test' -Wait -PassThru -WindowStyle Hidden
    if ($result.ExitCode) { throw 'The extracted launcher failed its smoke test.' }
    Get-FileHash -LiteralPath $zipPath -Algorithm SHA256
} finally {
    [IO.File]::Delete($exe)
    [IO.File]::Delete($guide)
    [IO.Directory]::Delete($checkDir)
}
