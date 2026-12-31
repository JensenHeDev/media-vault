[简体中文](ADR-001-tech-stack.md) | **English**　·　[Home](../README.en.md) · [Architecture](architecture.md) · [Development](development.md)

# ADR-001 · Go for the local media index

Accepted on 2026-12-30. The initial target is Windows amd64. The repository uses the MIT license.

## Decision

Use Go 1.25 or later for a single executable containing the Windows workbench and offline CLI. A root and relative path identify a file location. SHA-256 identifies content. Two 64-bit perceptual hashes provide similarity signals. No arguments or `desktop` opens a dedicated window. `scan`, `search`, `inspect` and `dedupe` remain available offline.

The snapshot prototype used the standard library. The current desktop uses go-webview2 and the modules in [go.mod](../go.mod). With a populated module cache, the program builds offline with CGO disabled. Windows supplies SQLite and WebView2. Optional video tools are installed independently.

## Alternatives and evidence

These are observations from the original local evaluation. The comparison addressed packaging and implementation cost. No cross-language timing study was performed.

| Toolchain | SQLite and distribution | Image processing and integration |
| --- | --- | --- |
| Go 1.27.5 | Native executable. No standard SQLite driver. System SQLite 3.43.2 passed the in-memory FTS5 probe | Standard PNG, JPEG, GIF, CRC, zlib and binary readers. Arrays suit downsampling and DCT. Embedded resources, HTTP and cancellable child processes are built in |
| Rust 1.101.0 / Cargo 1.101.0 | Native executable. Offline SQLite integration would require additional cached crates and build choices | DCT loops are straightforward. Image, compression, JSON and HTTP integration require more assembly |
| Node.js 22.23.1 / pnpm 12.30.1 | The experimental built-in SQLite passed FTS5. Single-executable distribution requires runtime preparation and injection | Good web and process support. Image decoding needs dependencies and CPU-heavy batches need workers |
| Python 3.12.10 / uv 0.14.0 | Built-in SQLite 3.49.1 passed FTS5. Distribution would bundle the interpreter and extensions | The standard library handles chunks, compression and JSON. Pixel work typically adds Pillow or NumPy |

The initial priority was incremental scanning and image analysis with a locally available toolchain. Go met that goal without a separate application runtime or web framework. The costs are a platform-specific database adapter and a limited set of built-in image decoders.

## Storage and media

- [internal/sqlite](../internal/sqlite) loads the system DLL on Windows amd64 and arm64. SQLite 3.35+ supplies RETURNING. The adapter probes FTS5 in memory, including binding, insertion and MATCH. Database-free scans remain available without SQLite. System versions and compilation options vary.
- A catalog binds to a root identifier. Snapshots and database schemas have independent versions. Version 2 snapshots add video properties and accept same-root version 1 image caches. The catalog separates assets, prompts, workflows, graphs, tags and ratings. Seeds use decimal text and nanosecond times use signed 64-bit integers.
- CLI indexing reads a baseline in a transaction, releases the connection for discovery and analysis, then checks the revision under BEGIN IMMEDIATE. Asset and FTS updates commit together. Stale results are rejected. Annotations survive only when path and digest match. FTS5 uses literal terms with extra boundaries for Chinese text. List queries omit raw graphs.
- Indexes and caches live outside the source. Scanning leaves originals in place. Confirmed desktop actions can move, restore or permanently remove files. CLI indexing commits a completed scan as a unit. Streaming desktop indexing commits batches.
- Video tools receive separate arguments, restricted protocols, bounded output and deadlines. Probe, frame extraction and WebP encoding get 8, 12 and 5 seconds. A scaled keyframe supplies both hashes and the poster. Atomic cache replacement is independent of SQLite. Stale cache files may remain. The project does not redistribute codecs or video binaries.
- Exact groups share a digest. One representative with a pHash per digest enters same-kind comparisons. Inclusive Hamming distance defines edges in a graph. Components can include indirect neighbors. Only extra exact copies contribute to estimated redundant bytes.

## Desktop boundary and lifetime

The host embeds static files and serves them over a random IPv4 loopback port for on-demand images and video ranges. There is no public listener, address file, independent browser frontend or fallback website. Native WebView2 request handling attaches a fresh session credential only to the exact app origin. The server checks it before dispatch, strips it and enforces Host, origin, fetch metadata and content restrictions. The credential stays out of page scripts, URLs, logs and wake events. This boundary does not protect against local access to process memory or database files.

The GUI build uses the Windows subsystem. A locked STA thread hosts WebView2. The host restricts navigation and new windows and disables host objects, script messages, developer tools and the default context menu. Initial navigation must succeed before the window is shown. Closing, quitting or a fatal startup failure cancels the service and workers and releases locks. Background mode hides the loaded window.

The default profile is `%LOCALAPPDATA%\MediaVault`. `desktop -data DIR` selects a separate profile. An exclusive lock and a Windows event named from directory identity allow a second launch to show the existing window. Older instances without a compatible event must exit normally. `window.json` stores bounds, adjusted to available monitors. Legacy browser settings are ignored.

## Multiple roots and streaming

Each non-overlapping local root has a database, writer and independent query path. Removing a root detaches its monitor and scan. Recursive change notifications are coalesced and periodic checks cover temporary outages. Reads are scoped with `os.Root` and verify indexed versions. The tree aggregates indexed paths, expands up to 120 siblings at a time and avoids retaining very large trees. Optimistic annotation updates check the digest and initial values. HTTP 412 leaves the draft available.

Two roots can discover files concurrently. Enumeration reads 128 entries at a time. On Windows, batches of up to 32 existing entries share up to three workers while preserving order. The first published batch holds up to 32 items, later batches 96, with a 250 ms flush. Reusable video cache entries can be enumerated once when enough candidates exist. Analysis rechecks the poster before reuse.

Pending rows shadow older records until fingerprinting completes. They support filename search and size/time-checked previews. Two shared analysis slots favor recently modified files. Batches of 16 items or 250 ms replace records transactionally. A failed batch rolls back independently. Only complete traversal and root validation permit removal of missing or excluded entries. Temporarily inaccessible existing records survive. Restart checks pending work. A short history of changed paths allows the UI to refresh affected pages while preserving focus, playback and drafts.

## File operations and recovery

Desktop cleanup accepts a frozen list of up to 20,000 targets and 16 MiB. Responses stream ordered, independent results. Originals carry path, digest, size and modification time. Trash references carry a registered root and record ID. Emptying expands to listed IDs. No recursive deletion is exposed. The service excludes competing scans or moves while performing a batch.

Local NTFS operations check directory and file handles, reject links and read-only files, and recheck content. A durable `media_trash` intent precedes a same-volume rename. Index entries, annotations, workflow bytes and the move are coordinated in a second transaction. Restores require the original directory and refuse to overwrite. Trash previews use stored identities and validated content. Video playback supports ranges.

Permanent deletion records a separate `media_purge` intent with parent and file identities. The service marks the verified handle for deletion, closes it and confirms absence relative to the pinned parent before committing. SQLite and filesystem changes cannot commit atomically together. Restart and rescan reconcile identities and names without replaying deletion. Ambiguity keeps the intent pending and blocks further writes.

Exact keeper checks use an accessible matching digest. Visual groups are recomputed at the requested threshold. Automatic folder rules apply only to exact groups and retain a copy. Explicit whole-group consent must match the complete current group and member versions. Unlisted exact copies of visual representatives are excluded. A partial failure requires renewed review.

## Duration and language

Both sort directions place known positive durations first. Only an explicit strict upper bound restricts the set to analyzed videos with a positive duration. Merging uses sort key, root order and path. Analysis may move an item across pages, so loaded ranges are reconciled.

`folders.json` stores `system`, `zh-CN` or `en`. New profiles follow the system. Missing language fields in older profiles retain Chinese. Message keys and structured errors keep translations separate from user data. CLI `--lang` affects per-invocation help and readable messages. JSON contracts remain stable.

## Snapshot and analysis constraints

Snapshots bind to a digest of the absolute root path. This prevents accidental cross-root reuse. Only trust local inputs you control. Use `-verify` after restoring a backup or preserving size and modification time across edits. Access-denied and locked paths carry warnings. A failed root, changed file during reading, cancellation or index failure aborts a full CLI scan.

PNG parsing checks CRCs and bounds decompression. Connected ComfyUI sampler inputs take precedence over SD parameters. Images have a 64 MiB and 32 million pixel decode budget. Transparent pixels are composited over black. dHash compares neighboring columns in a 9 × 8 grayscale image. pHash compares low-frequency coefficients of a 32 × 32 DCT to a median. Both are stored as 16 hex digits. Algorithm or snapshot changes require a version review and cache invalidation.

[Architecture](architecture.md) · [Development](development.md) · [Home](../README.en.md)
