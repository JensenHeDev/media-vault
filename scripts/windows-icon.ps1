# Run in a Visual Studio developer shell with Node, Windows SDK and MSVC.
# Only needed after changing internal/workbench/static/mark.svg.
param(
    [Parameter(Mandatory)][string]$IconTool,
    [string]$RC = 'rc.exe',
    [string]$CvtRes = 'cvtres.exe',
    [string]$Objcopy = 'llvm-objcopy.exe'
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$tool = (Resolve-Path -LiteralPath $IconTool).Path
$dir = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString()))
Push-Location -LiteralPath $dir.FullName
try {
    & node $tool --input (Join-Path $root 'internal/workbench/static/mark.svg') --format ico --out .
    if ($LASTEXITCODE -ne 0) { throw 'Unable to render mark.svg' }
    Set-Content -Encoding ascii -LiteralPath 'app.rc' -Value '1 ICON "icon.ico"'
    & $RC /nologo /fo app.res app.rc
    if ($LASTEXITCODE -ne 0) { throw 'Unable to compile icon resources' }
    foreach ($arch in 'amd64','arm64') {
        $machine = if ($arch -eq 'amd64') { 'X64' } else { 'ARM64' }
        $name = "icon_windows_$arch.syso"
        & $CvtRes /NOLOGO "/MACHINE:$machine" "/OUT:$name" app.res
        if ($LASTEXITCODE -ne 0) { throw "Unable to generate $name" }
        # MSVC includes build paths and an absolute @comp.id symbol unsupported by Go.
        & $Objcopy '--remove-section=.debug$S' '--strip-symbol=@comp.id' $name
        if ($LASTEXITCODE -ne 0) { throw "Unable to strip compiler metadata from $name" }
        # The COFF timestamp is irrelevant to Go. Keep generated files reproducible.
        $bytes = [IO.File]::ReadAllBytes((Join-Path $dir.FullName $name))
        [Array]::Clear($bytes, 4, 4)
        [IO.File]::WriteAllBytes((Join-Path $root "cmd/media-vault/$name"), $bytes)
    }
} finally {
    Pop-Location
    foreach ($file in 'app.rc','app.res','icon.ico','icon_windows_amd64.syso','icon_windows_arm64.syso') {
        Remove-Item -LiteralPath (Join-Path $dir.FullName $file) -Force -ErrorAction SilentlyContinue
    }
    if (-not (Get-ChildItem -LiteralPath $dir.FullName -Force)) { Remove-Item -LiteralPath $dir.FullName }
}
