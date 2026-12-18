$ErrorActionPreference = 'Stop'
$previousCgo = $env:CGO_ENABLED
Push-Location -LiteralPath $PSScriptRoot
try {
    $manifest = Get-Content -LiteralPath 'module.json' -Encoding UTF8 -Raw | ConvertFrom-Json
    $name = "$($manifest.id)-v$($manifest.version)-windows-amd64.zip"
    $env:CGO_ENABLED = '0'
    if ((go env GOOS) -ne 'windows' -or (go env GOARCH) -ne 'amd64') {
        throw 'Run this build on Windows x64 with Go 1.25 or newer.'
    }
    go test -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw 'Go tests failed' }
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'Go vet failed' }
    New-Item -ItemType Directory -Force -Path 'bin','dist' | Out-Null
    go build -trimpath -buildvcs=false -ldflags '-s -w -H=windowsgui' -o $manifest.entry.command .
    if ($LASTEXITCODE -ne 0) { throw 'Build failed' }

    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $package = Join-Path $PSScriptRoot "dist/$name"
    $stage = "$package.$([Guid]::NewGuid().ToString('N')).tmp"
    $zip = [System.IO.Compression.ZipFile]::Open($stage,[System.IO.Compression.ZipArchiveMode]::Create)
    try {
        $files = @('module.json',$manifest.entry.command,$manifest.assets.cover,$manifest.assets.icon,'README.md','LICENSE','NOTICE')
        foreach ($item in $files) {
            $source = Join-Path $PSScriptRoot $item
            $entry = $zip.CreateEntry($item,[System.IO.Compression.CompressionLevel]::Optimal)
            $entry.LastWriteTime = [DateTimeOffset]::new(2026,1,1,0,0,0,[TimeSpan]::Zero)
            $stream = $entry.Open()
            try {
                $reader = [System.IO.File]::OpenRead($source)
                try { $reader.CopyTo($stream) } finally { $reader.Dispose() }
            } finally {
                $stream.Dispose()
            }
        }
    } finally {
        $zip.Dispose()
    }
    Move-Item -LiteralPath $stage -Destination $package -Force
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $package).Hash.ToLowerInvariant()
    "$hash  $name" | Set-Content -LiteralPath "$package.sha256" -Encoding ASCII
    Write-Output "$package  $hash"
} finally {
    Pop-Location
    $env:CGO_ENABLED = $previousCgo
}
