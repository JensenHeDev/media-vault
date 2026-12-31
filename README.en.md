<div align="center">

<a href="README.md">简体中文</a> &nbsp;|&nbsp; <strong>English</strong>

<p>
  <a href="https://github.com/JensenHeDev/media-vault/tree/main"><img height="23" src="https://img.shields.io/badge/GitHub-main-644bc4?style=for-the-badge&amp;logo=github" alt="GitHub · main" /></a>
  <a href="asset/asset.go"><img height="23" src="https://img.shields.io/badge/Snapshot-v2-9561d1?style=for-the-badge" alt="JSON snapshot v2" /></a>
  <a href="docs/development.md"><img height="23" src="https://img.shields.io/badge/Desktop-Windows-1675bf?style=for-the-badge" alt="Windows desktop" /></a>
  <a href="go.mod"><img height="23" src="https://img.shields.io/badge/Go-1.25%2B-087e99?style=for-the-badge&amp;logo=go&amp;logoColor=white" alt="Go 1.25+" /></a>
  <a href="https://github.com/JensenHeDev/media-vault/stargazers"><img height="23" src="https://img.shields.io/github/stars/JensenHeDev/media-vault?style=for-the-badge&amp;color=f6b93b&amp;label=Stars" alt="GitHub Stars" /></a>
  <a href="LICENSE"><img height="23" src="https://img.shields.io/badge/License-MIT-188269?style=for-the-badge" alt="MIT License" /></a>
</p>

<img src="docs/assets/branding/mv-hero-banner-en.jpg" width="100%" alt="Media Vault for Windows. Browse local AI images and videos, find prompts and workflows, and compare duplicates." />

</div>

# Media Vault · A local library for AI images and videos

All you remember about last week's render is the word “mountain” in the prompt. The filename is a string of digits. Search for “mountain” in Media Vault, open the matching image and export the ComfyUI workflow if the file contains it.

Media Vault is an offline Windows desktop app and CLI. Browse folders across drives in one view while the originals stay in place. Indexing, search and duplicate detection run locally.

[Quick start](#quick-start) · [Search and filters](#search-and-filters) · [Cleanup and recovery](#cleanup-and-recovery) · [Command line](#command-line) · [Architecture](docs/architecture.md) · [Development](docs/development.md)

## Quick start

On **Windows x64** with Go 1.25 or later, open PowerShell in the repository root. The first build needs the [Go module dependencies](go.mod).

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-desktop.exe ./cmd/media-vault
```

1. Double-click `dist\media-vault-desktop.exe`. The app uses the system WebView2 Runtime and SQLite 3.35+ with FTS5. The executable embeds the interface, scripts and icons.
2. Select **Choose folders**. Hold Ctrl to select several, or choose **Enter a folder path**. Each root includes its subfolders. Start with a copy of a small collection.
3. Browse as soon as the first files appear. Fingerprints, prompts, dimensions and video posters arrive in the background. For video durations and posters, put `ffprobe` and `ffmpeg` on PATH, restart the app and rescan.
4. Go to **Library settings → Preferences → Language** to switch between English, Simplified Chinese and the system language. Your filters and unsaved edits stay in place.

> New profiles follow the system. Older profiles without a language field keep Simplified Chinese. The native folder picker uses the Windows language. You can send the app to the background. Closing the main window exits the app.

## Search and filters

| Goal | How |
| --- | --- |
| Recover generation settings | Press `/` and search filenames, prompts, models, tags or workflow text. Open details to copy the prompt or export an embedded workflow as JSON. |
| Find large files from one day | Enter `date:2026-01-01 size:>10MB`. The date uses local modification time. Size units are powers of 1024. |
| Browse by duration | **Shortest first** and **Longest first** change order only. Known durations come first in both directions, followed by images and unknown durations. |
| Find clips shorter than three seconds | Choose **Duration → Under 3 seconds**. Only analyzed videos with a positive duration qualify. Exactly three seconds is excluded. Custom bounds accept seconds or minutes. |
| Rate candidates | Enter one tag per line in details, pick a star rating and select **Save annotations**. Tags and ratings live in the index. |

PNG files can carry ComfyUI prompt graphs, workflows and Stable Diffusion parameters. Extraction depends on what the file contains. See [media analysis](docs/architecture.md#media-analysis) for decoding, poster and playback support.

## Cleanup and recovery

Start with **Compare duplicates**. Exact groups share a SHA-256 digest. Preview automatic marks using folder priorities and protected folders. Automatic rules keep at least one copy. Review visual matches manually. A matching keyframe does not establish that two entire videos are identical. Marking or exporting a list leaves the originals untouched.

- **Check the scope.** Ctrl+A selects loaded items with completed fingerprints. **Select all matches** freezes the list across pages and skips pending items. Preview or exclude individual files in the confirmation dialog. Removing an entire group requires separate consent.
- **Keep a way back.** **Move to recently deleted** moves the original into `.media-vault-trash/` under the same root. It still takes up space. Undo immediately or restore from **Recently deleted** later. Restoring never overwrites another file.
- **Permanent deletion cannot be undone.** It bypasses the Windows Recycle Bin. Removing 50 or more files permanently or emptying Recently deleted requires an extra confirmation. Each batch is limited to 20,000 items and a 16 MiB request. File operations require eligible regular files on local NTFS.

Back up the originals, trash directory and corresponding indexes in `%LOCALAPPDATA%\MediaVault` together. Removing a folder from the app detaches it. A successful rescan drops annotations for missing or newly excluded paths. If verification is pending, check the drive and original path before rescanning. See [recovery and limits](docs/architecture.md#cleanup-and-recovery).

## Command line

Prepare a media folder at `..\media` outside the checkout. Keep the database outside that folder. Build a console copy to see output in PowerShell. `dedupe` produces a report only.

```powershell
go build -trimpath -o dist/media-vault-cli.exe ./cmd/media-vault
$vault = ".\dist\media-vault-cli.exe"
& $vault --lang en help
& $vault scan -db library.db ..\media
& $vault search -db library.db -limit 20 "mountain"
& $vault dedupe -db library.db -threshold 6
```

Place `--lang en` or `--lang zh-CN` before the command to select help and user-facing messages. Flag names, user content and JSON fields stay unchanged. The v2 badge refers to the JSON snapshot format. See [CLI examples](docs/development.md#cli-examples) for incremental scans, snapshots and annotations.

## Project resources

[Architecture](docs/architecture.md) · [Development, tests and distribution](docs/development.md) · [ADR-001](docs/ADR-001-tech-stack.en.md) · [MIT license](LICENSE) · [Third-party notices](internal/workbench/static/notices.txt)

Social preview (1280 × 640) · [简体中文](docs/assets/branding/mv-social-preview-zh.png) · [English](docs/assets/branding/mv-social-preview-en.png)
