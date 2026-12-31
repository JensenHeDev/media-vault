[简体中文](architecture.zh-CN.md) | **English**　·　[Home](../README.en.md) · [Development](development.md) · [ADR-001](ADR-001-tech-stack.en.md)

# Media Vault architecture

A file can appear in the gallery before its analysis finishes. Discovery establishes a path, analysis establishes content identity, and an explicit cleanup decision authorizes a file operation. Each stage has its own checks.

```mermaid
flowchart TD
  A["Local media roots"] --> B["Discover paths and versions"]
  B --> C["Pending rows and filename search"]
  C --> D["Fingerprints, metadata and video"]
  C --> E[("SQLite and FTS5 per root")]
  D --> E
  E --> F["WebView2 workbench"]
  E --> G["Cross-folder review"]
  G --> F
  F --> H["Confirmed file operations"]
  H --> I["Trash and purge intents"]
  I --> E
  A --> J["Separate CLI scan"]
  J --> K["Snapshot or CLI database"]
```

## Components and lifecycle

| Entry point | Responsibility |
| --- | --- |
| [cmd/media-vault](../cmd/media-vault) | Parse arguments, host the Windows window and loopback service, run offline commands |
| [internal/workbench](../internal/workbench) | Manage profiles, roots, watchers and requests, merge results, validate cleanup targets |
| [scanner](../scanner) · [catalog](../catalog) · [internal/sqlite](../internal/sqlite) | Walk roots, reuse fingerprints, manage transactions, FTS5 and the system SQLite adapter |
| [asset](../asset) · [metadata](../metadata) · [media](../media) · [phash](../phash) | Build snapshots, parse PNG metadata, analyze video keyframes and compute perceptual hashes |
| [dedupe](../dedupe) · [static](../internal/workbench/static) | Group duplicates, preview media, apply keeper rules, review cleanup and restore results |

With no arguments or with `desktop`, the host locks `desktop.lock` exclusively. Another launch for the same profile signals a Windows event to show the existing window. Background mode keeps indexing and watching. Closing the window or quitting cancels tasks, closes the listener and databases, and releases the lock. Startup failures trigger cleanup and diagnostics. There is no standalone browser mode.

WebView2 and the indexes initialize concurrently. The initial folder response can include the first 48 items in the default view. The app prioritizes the leading preview and fetches the tree and facets. The tree aggregates descendants from indexed paths and adds up to 120 siblings at a time. Choosing a folder resets filters and includes descendants. First-screen and full-scan timings are separate.

## Storage and monitoring

The default profile is `%LOCALAPPDATA%\MediaVault`. Use `desktop -data DIR` for another local profile. Keep profiles and media roots separate. Roots must be local, non-overlapping directories. UNC paths and directory links are excluded.

- `folders.json` stores root order, language, startup scanning, monitoring and ignore rules. Changes replace the file via a temporary sibling. `window.json` stores position and maximized state. WebView2 has its own local data.
- Each root has a separate SQLite index and video cache keyed by root identity. Detaching keeps the index and annotations for reattachment at the original path. Desktop mode does not import CLI databases automatically.
- Startup scanning and monitoring default to on. Recursive notifications coalesce per root. Changes during a scan queue another pass. Periodic checks cover unavailable notifications. Offline roots keep their indexes. Reconnect the drive to open originals.
- Default case-sensitive exclusions are `.git/`, `node_modules/`, `__pycache__/`, `Cache/`, `Apps/`, `VoiceStudio/` and `*.tmp`. Use one pattern per line. A final `/` limits matches to directories. A `**` component spans zero or more levels. Saving changes rescans roots. Saving an empty list disables exclusions. CLI scans take explicit `-ignore` arguments each time.

## Scanning and indexing

1. **Discover.** Up to two roots are walked concurrently. Links and non-regular files are skipped. The first batch holds up to 32 items, subsequent batches up to 96. A 250 ms timer flushes partial batches. Relative path, size and nanosecond modification time determine reuse. For edits that preserve both size and time, use `scan -verify` in the CLI.
2. **Stage.** New and changed items enter `pending`. The `inventory` view shadows older rows. Filename search and previews can work immediately. Stale digests, prompts and annotations stay hidden. Pending items cannot be annotated, cleaned up or shared through the digest cache.
3. **Enrich.** Two analysis slots prioritize recent changes. Short transactions update assets and full-text search every 16 items or 250 ms. Committed batches survive cancellation. The next launch checks unfinished work.
4. **Reconcile.** Removing missing and excluded rows requires a complete walk and a root identity check. Previously indexed paths blocked by permissions or exclusive locks retain their records. Settings show skip counts and the first eight relative paths.

CLI `scan -db` reads a revision, analyzes outside the transaction, then checks the revision and commits in one write transaction. Stale writers fail. A database-free scan accepts v1 or v2 snapshots of the same root and writes v2. Schema and snapshot versions evolve independently.

## Media analysis

- **Images.** PNG, JPEG and GIF files within 64 MiB and 32 million pixels receive dHash and pHash values. Animations use the default image or first frame. PNG parsing checks chunks and limits decompression. ComfyUI sampler inputs take precedence over SD parameters. Custom nodes may be opaque. The scanner recognizes more extensions than the built-in decoders support.
- **Videos.** Indexed scans use local `ffprobe` and `ffmpeg` with 8, 12 and 5 second limits for probing, frame extraction and WebP encoding. The first keyframe of a non-cover video stream supplies perceptual hashes and a poster up to 320 pixels on its longest side. Posters are keyed by digest. Missing tools or decoding errors preserve available fields and warnings. Rescan to regenerate missing posters. Playback depends on WebView2 codecs.
- **Resources.** Image previews use a decode queue and a bounded memory cache. Reads still check path, size and time. Videos support Range requests. Workflow export preserves the stored JSON bytes. Save exports outside media roots.

### Previews and timing

On-demand PNG, JPEG and GIF previews have a maximum edge of 512 pixels. The JPEG LRU cache holds up to 1,024 entries and 32 MiB of buffers. WebView2 can decode WebP, BMP and AVIF directly and may read the whole file. The grid keeps a 600 CSS pixel margin above and below the viewport. Beyond it, thumbnail sources are released while tiles and keyboard focus remain. Duplicate reports up to 8 MiB can be reused for matching scan and annotation revisions and threshold.

The status bar and library settings distinguish the first grid, first visible preview and per-root timings. Grid time runs from process creation, or the add request in an empty library, until visible tiles pass a paint frame. Preview time also requires a loaded visible thumbnail. Hidden windows and covering dialogs delay these readings. Per-root time starts when the scan acquires a slot. Final average throughput divides successfully synced items by elapsed time, excluding retained inaccessible entries.

## Queries and language

FTS5 combines literal terms with AND and adds boundaries around Chinese characters. Exact tag and model filters are case-sensitive. Desktop search also parses `size:` and local calendar days via `date:`. Default pagination follows root order, then path or relevance within each root. Explicit sorts use a [bounded merge](../internal/workbench/order.go) across roots. Ties follow root order and then path within the root.

Duration sorts put images and unknown durations last in both directions. Upper bounds require completed analysis and `0 < duration_ms < bound`. Custom input converts seconds or minutes to milliseconds, from 1 ms to 365 days. Invalid drafts preserve the applied bound. Incoming analysis refreshes the loaded range when sorting by duration.

Annotations follow an unchanged path and digest. Saving checks the initial tags, rating and file version. A stale edit returns HTTP 412. Copy the draft before reloading. A language switch refreshes labels and formatting while preserving content, drafts, pagination and selections. `system` uses Simplified Chinese for Chinese locales and English otherwise. Profiles missing the field retain Chinese. CLI `--lang` is independent.

## Cleanup and recovery

Exact groups share SHA-256. For each media kind, one representative with a pHash per digest enters the similarity graph. Hamming distance at or below the threshold connects two representatives. Connected components form groups. The default is 6, with a range of 0–64. Endpoints may be far apart. Redundant bytes count only the logical size of extra exact copies.

1. Folder priorities, protection, removal preferences and scope apply to exact groups in this window. Preview before applying. The last automatic marking can be undone. Manual choices and unresolved ties are skipped by default. Group filters only affect browsing. Similar groups require human review.
2. Cross-page selection checks revisions and freezes a list. Filtering the confirmation by type or folder only changes visibility. Uncheck entries to exclude them. Batches allow up to 20,000 items and 16 MiB. Ordinary selection skips exact groups when every copy is selected. Whole-group removal from comparison requires separate consent and fresh checks of members and versions. Unlisted exact copies of similar items are excluded.
3. Local NTFS operations reject reparse points, hard links, read-only and unverifiable files. Content is read again and keepers are locked as needed. Recently deleted renames each file to `.media-vault-trash/<id>.mvtrash` under its root. The index retains annotations and workflow data. Restoration needs the original directory and a free destination.
4. Permanent deletion targets selected originals or trash records directly, bypasses the Recycle Bin and provides no secure erasure. Emptying covers only listed verifiable records. Each item commits independently. After interruption, inspect both locations and the index, then rescan. Reconciliation checks outstanding intents without repeating deletion. Uncertain state pauses writes for that root.

## Local access boundaries

The window uses embedded resources and an IPv4 loopback service on a random port. The native host attaches a session credential to same-origin requests. The service checks Host, origin and request type. An ordinary browser cannot open the workbench directly. Media access is scoped to registered paths and indexed files. Restrict access to databases, snapshots, prompts, workflows and previews. Back them up privately. Local programs with file or process-memory access may still read them.

[Development guide](development.md) · [Design decisions and transactions](ADR-001-tech-stack.en.md) · [Home](../README.en.md)
