[简体中文](development.zh-CN.md) | **English**　·　[Home](../README.en.md) · [Architecture](architecture.md) · [ADR-001](ADR-001-tech-stack.en.md)

# Development, testing and distribution

## Prerequisites

Run these PowerShell examples from the repository root on Windows x64. PowerShell 7.4+ preserves the native program's UTF-8 bytes when redirecting snapshot output.

| Dependency | Purpose |
| --- | --- |
| Go 1.25+ | Build and Go tests. [go.mod](../go.mod) and [go.sum](../go.sum) record dependencies |
| System `winsqlite3.dll`, SQLite 3.35+ with FTS5 | Desktop and indexed CLI scans. The adapter covers Windows amd64 and arm64. Primary validation targets amd64 |
| Microsoft Edge WebView2 Evergreen Runtime | Desktop window. No separate frontend server is needed |
| `ffprobe` and `ffmpeg` | Optional local video probing, keyframes and posters. FFmpeg needs the `libwebp` encoder for posters |
| Node.js 22.7+ | Embedded JavaScript tests. Use a current 22.x patch. The desktop app runs without Node.js |

For an initial online setup, run `go mod download`. For offline builds, prepare the matching toolchain and module cache first, then set `GOTOOLCHAIN=local` and `GOPROXY=off`. Missing modules must be supplied before the build. Other operating systems can run database-free snapshot scans. The desktop requires Windows.

## Build

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-desktop.exe ./cmd/media-vault
go build -trimpath -o dist/media-vault-cli.exe ./cmd/media-vault
```

Both executables use the same entry point. The desktop build sets the Windows GUI subsystem so a double-click opens the app without a console. Omit `-s -w` for debugging. Use the console build for interactive commands and synchronous scripts. Choose fresh output names to keep the previous working executable.

For manual checks, pass `desktop -data DIR` with a separate writable local profile and add copies of test files only. Launching without arguments uses the default profile. A second launch wakes the existing instance. Retired options include `serve`, `-web` and `-no-browser`.

## CLI examples

Prepare synthetic files in `..\media` next to the checkout. The examples assume a `renders/fern.png` with `mountain` and `demo.safetensors` in its PNG parameters. Substitute a relative path from search and an actual model name. The database parent must exist. Keep the database, sidecars and cache outside the media root.

```powershell
$vault = ".\dist\media-vault-cli.exe"
& $vault --lang zh-CN help
& $vault --lang en search -h
& $vault scan -db library.db -ignore "drafts/" ..\media
& $vault search -db library.db -limit 20 "mountain"
& $vault inspect -db library.db "renders/fern.png"
& $vault inspect -db library.db -tag landscape -tag favorite -rating 5 "renders/fern.png"
& $vault search -db library.db -tag favorite -min-rating 4 -model demo.safetensors
& $vault dedupe -db library.db -threshold 6
& $vault scan -verify -db library.db -ignore "drafts/" ..\media
```

- Place `--lang en` or `--lang zh-CN` before the command. Put flags before positional arguments. Insert `--` before a search term or path beginning with a dash. JSON goes to stdout. Diagnostics and subcommand help may use stderr. Check exit codes in scripts.
- `scan -db` binds a database to one root. Repeat the same path and ignore rules on rescans. `-verify` forces a reread. `search` defaults to 25 items per page. Use `-limit` from 1 to 500 and `-offset` to skip results. Search omits raw graphs. `inspect` returns the full record.
- Repeated `-tag` flags on `inspect` replace the tag set. Use `-clear-tags` to clear it. Ratings range from 1 to 5, with 0 to clear. Omitted fields are preserved. Annotations change the database only. The `dedupe` threshold is inclusive. `redundant_bytes` estimates extra exact copies by logical size. Hard links, compression and allocation affect actual savings.
- `library.db.thumbs/` holds regenerable posters. Snapshots, indexes, search results and exports may contain paths, prompts and workflows. Keep them out of version control and public logs.

### Database-free snapshots

Reuse `$vault` from above. Choose fresh output names and keep the previous successful snapshot. The shell creates the destination before scanning. Use either `-previous` or `-db`. Snapshot mode fingerprints videos and analyzes image content.

```powershell
& $vault scan -ignore "drafts/" -ignore "temp/**/preview*.png" ..\media > first.snapshot.json
& $vault scan -previous first.snapshot.json -ignore "drafts/" -ignore "temp/**/preview*.png" ..\media > next.snapshot.json
```

`hashed` and `reused` count new and reused fingerprints. `removed` lists missing or excluded paths. `warnings` reports `permission_denied` or `file_busy` and `retained` identifies prior records kept as a result. Preserve 64-bit precision for `seed` and `mtime_ns`. Only reuse trusted snapshots of the same root.

## Tests and performance

The default checks use synthetic fixtures. Clear opt-in native switches in the current process first to avoid opening visible windows. Formatting and whitespace checks normally print nothing. Check each exit code.

```powershell
$env:CGO_ENABLED = "0"
$env:MEDIA_VAULT_BASELINE_EXE = $null
$env:MEDIA_VAULT_TEST_EXE = $null
$env:MEDIA_VAULT_NATIVE_GATE = $null
$env:MEDIA_VAULT_STARTUP_TIMING = $null
gofmt -l .
go vet -p 2 ./...
go test -p 2 -count=1 ./...
go test -p 2 -count=3 -run '^Test(Trash|Cleanup|Duration)' ./catalog ./internal/workbench
node --test scripts/i18n.test.mjs scripts/trash-ui.test.mjs
git diff --check
```

The [test scripts](../scripts) check translation keys, placeholders, cleanup errors, folder rules, whole-group consent, frozen selections and interrupted operations. Go tests cover SQLite queries, scanning, file identity checks, deletion, restoration, CLI and startup paths. Windows file-operation tests need a temporary directory on local NTFS.

```powershell
go test -count=1 -v -run '^TestStartupResources$' ./internal/workbench
go test -run '^$' -bench '^BenchmarkSearch12000$' -benchtime=1x ./catalog
```

The first command times embedded resources. The second exercises queries over a 12,000-record index. One iteration is a smoke check. For comparisons, hold the dataset, drive, tools and cache state constant. Track first batch, first preview, discovery and full analysis separately.

The optional `TestNativeDesktop` reads `MEDIA_VAULT_TEST_EXE`. `TestNativeStartupComparison` also needs `MEDIA_VAULT_BASELINE_EXE`. Both open real windows. Use them only in a dedicated interactive environment. `MEDIA_VAULT_STARTUP_TIMING=1` writes WebView2 milestones to redirected stderr. Headless regression runs exclude these checks.

## Changes and distribution

1. `go:embed` packages scripts and styles. Register new scripts in the [resource routes](../internal/workbench/app.go) and startup tests. Update [both catalogs](../internal/workbench/static/locales) together. Preserve placeholders and error codes. Check narrow layouts, focus, drafts, selection and warnings after switching language.
2. The icon source is [mark.svg](../internal/workbench/static/mark.svg). To regenerate the icon objects, run [windows-icon.ps1](../scripts/windows-icon.ps1) in a developer PowerShell with the Windows SDK, LLVM, Node and a local electron-builder icon bundle. Point `-IconTool` at the script in that bundle. Check both amd64 and arm64 resources.
3. Run regressions on a clean checkout and build a separate candidate. Verify PE GUI subsystem 2, architecture, build information and SHA-256. Include the [MIT license](../LICENSE) and [third-party notices](../internal/workbench/static/notices.txt) with distributions. System runtimes and video tools are supplied separately.

```powershell
go version -m .\dist\media-vault-desktop.exe
Get-FileHash .\dist\media-vault-desktop.exe -Algorithm SHA256
```

Before committing, review new files, bilingual links, examples and branding. Exclude executables, profiles, personal media, indexes, logs and local coordination files. Pushing source, tagging, publishing a release and changing the GitHub social preview are separate actions.

## Troubleshooting

| Symptom | Action |
| --- | --- |
| An older instance holds the profile | Quit it normally, check shortcut arguments and launch again |
| Window fails to load | Repair the WebView2 Evergreen Runtime and check profile write access |
| System SQLite lacks FTS5 | Use a compatible Windows environment or start with a database-free snapshot |
| Unreadable files or missing video posters | Check permissions, file locks, drive availability and tool paths, then rescan |
| Restore conflict or pending verification | Recreate missing parents, move conflicting files aside, check exclusions and both locations, then rescan. Avoid repeating deletion |

[Architecture](architecture.md) · [Technology decision](ADR-001-tech-stack.en.md) · [Home](../README.en.md)
