# Media Vault

Media Vault indexes local AI images and videos, finds prompts and workflows, and reports duplicate files. Scanning and CLI commands leave originals in place. The Windows desktop can move individual files to a recoverable, per-library trash folder. One offline executable provides a Chinese-language Windows desktop app and command-line tools.

## Quick start on Windows

1. 双击 `dist\media-vault.exe`。程序会用系统 WebView2 打开独立窗口，无需 PowerShell。可以把 EXE 单独复制到其他位置。
2. 点击 **选择文件夹**，可按 Ctrl 多选。也可以点 **输入文件夹路径**，粘贴本机绝对路径。添加父目录即可自动收录其子目录。
3. 在 **管理目录** 中继续添加其他硬盘上的文件夹。素材库默认合并显示全部目录，支持按目录筛选、统一搜索、跨目录重复对比。结果按添加目录的顺序分页，每个目录内按路径或全文相关性排序。
4. 左栏展开媒体目录，选择任意层级即可查看该目录和所有后代的素材。目录树来自索引，只显示已添加的根和收录了素材的子目录。角标包含所有后代，悬停可查看图片和视频数。点击目录会清除当前筛选并显示该范围的全部素材，顶部类型按钮显示分项数量。点击根目录回到该库，点击「全部素材」回到所有库。同级超过 120 个文件夹时，点「更多目录」继续展开。中间可全文搜索、筛选、切换网格密度。选中素材后在右栏预览和标注。窄屏用左上角按钮展开侧栏，按 Esc 收起详情或侧栏。
5. 选择 **管理目录 → 转入后台** 可隐藏窗口并继续扫描和监控。再次双击程序会恢复同一窗口。关闭窗口或选择 **退出程序** 会停止后台任务并退出。程序会记住窗口位置、大小和最大化状态。
6. 标注只保存在索引里。如果保存时发现已有更新，请先复制需要保留的草稿，再点 **放弃草稿，载入最新标注**。

### 删除与恢复素材

- 在素材墙、筛选结果或重复对比中打开单个素材，点击详情栏 **删除**，或在已选卡片或详情栏按 **Delete**。确认框显示原路径和大小，默认选中 **取消**。按 Esc 取消。编辑标注时先保存或关闭详情放弃草稿。导出清理清单仍然只导出文件。
- 确认 **移到最近删除** 后，原件从原路径移入同一媒体根目录的 `.media-vault-trash/<随机编号>.mvtrash`。点击提示里的 **撤销**，或从侧栏 **最近删除 → 恢复** 找回文件及其已保存的标签、评分和工作流。关闭应用、重启或重扫后仍可恢复。移除媒体目录会隐藏相关记录，按原路径重新添加后可见。
- **仍占用磁盘空间。** 这是应用自管的回收目录，独立于 Windows 回收站，不自动清空，也没有永久删除入口。请保留回收目录与本机配置中的对应 SQLite 索引，备份时一并保存。索引记录了原路径和标注。改动回收文件、重建索引或迁移到其他卷可能导致应用无法恢复。
- 仅支持本机 NTFS 普通文件，拒绝链接、重解析点、只读文件和未完成指纹的素材。扫描中请等该库完成再操作。每次移动前都会重读并核对文件内容，大视频可能需要较长时间。遇到文件占用请关闭其他播放器再试。
- 恢复不会覆盖同名文件。原来的文件夹缺失时先重建，原路径被忽略时先修改规则。若原路径已占用，先保留并移走冲突文件，重扫后重试。若看到 **待核对**，请检查原件和提示中的回收文件是否可访问，再从 **管理目录** 重扫。应用仅核对中断的移动，不会自动重做删除。

### 边扫描边浏览

- 选择或重扫目录后，状态栏显示本轮已发现数量。桌面端首批最多发布 32 项，后续每批最多 96 项。每 250 毫秒也会发布不足一批的结果，已有内容继续可见。关闭「媒体库管理」即可边扫边看。目录角标包含暂时保留的旧记录，可能与本轮已发现数量不同。
- 选择 **最近修改**、**文件最大** 或 **文件名** 可跨目录排序。悬停查看名称、大小和修改时间。搜索框支持 `size:>10MB`、`size:<=1GB`、`date:2026-01-01`，可以和文件名等关键词组合。日期按本机时区计算，大小按 1024 进制换算。
- 列表建立后，后台优先处理最近修改的素材。状态栏显示需要补全的进度。哈希完成前可看原图、播放支持的原视频。标签、评分和重复对比在指纹确认后可用。提示词、工作流、图片尺寸和视频封面分批出现。关闭时已提交的记录保留，下次启动会恢复未完成的入库任务。
- **管理目录 → 偏好设置 → 扫描忽略规则** 中每行填写一条，保存后自动重扫所有库。默认跳过 `.git/`、`node_modules/`、`__pycache__/`、`Cache/`、`Apps/`、`VoiceStudio/`、`*.tmp`。匹配区分大小写，末尾的 `/` 限定目录，单独的 `**` 可跨任意层级。清空并保存可关闭忽略。恢复默认后需保存。CLI 继续使用显式 `-ignore`。
- **升级前请留意**，忽略规则同样适用于已收录的子目录。完整遍历成功后，排除项及已删除文件的索引、标签和评分会移除，原文件保留。仅因权限或独占锁暂时无法读取的旧记录会保留。

### 首屏与增量扫描

打开已有媒体库时，WebView2 与本机索引并行初始化。内嵌页面和脚本使用预设的内容类型，首个请求无需遍历 Windows 注册表。首次目录请求同时带回默认视图的前 48 项，先展示卡片，优先请求首张卡片的预览，再并行加载目录树和筛选统计。搜索、排序、筛选和后续轮询仍按当前视图查询。首次导入还没有卡片时，应用会在文件发现阶段的第一秒内更频繁地检查进度。

Windows 桌面增量扫描每批检查最多 32 个已收录文件，每个库最多 3 路并发。同一子目录中的文件可以共用目录句柄，仍逐个检查文件属性、占用和访问权限，并按遍历顺序交付结果。新文件使用目录枚举提供的属性，指纹计算和元数据补全在后续阶段执行。

当至少有 96 份视频分析结果可以复用时，首批发布后会分段读取封面目录。未找到或不符合要求的封面仍按文件检查，缺失或损坏到不足 20 字节的封面会重新进入补全队列。

### 查看扫描速度与首屏时间

底栏显示本次首屏时间、扫描耗时和平均速度。「管理目录」另列首张预览、每个目录的首批发现时间、发现耗时与速度、后台补全耗时。多库同时扫描时到底栏查看活动目录数，在管理页查看各库数据。完成后保留本次运行内每个目录最近一轮读数，下一次扫描会更新。

- 首屏从 Windows 创建进程算起，直到首批素材卡片进入可见区域并经过绘制帧。空库首次添加从提交添加请求算起。首张预览还需可见的缩略图加载成功。窗口隐藏或管理弹窗遮挡时，计时会等到列表可见。这两个读数采用 WebView2 的帧回调，包含界面和轮询耗时，不能等同于显示器实际出光时刻。
- 每库从取得扫描名额开始用单调时钟计时，包含目录检查、遍历、写入和后台补全。首批指第一批发现结果到达工作台，发现阶段结束于完成遍历和索引清理。发现速度按本轮发现数计算，补全期间按已复用和已处理数计算进度。结束时平均速度按本轮成功同步项数除以总耗时计算，排除因权限或占用保留的旧项。空目录显示零速。未发生的首屏或预览不显示计时。

### 桌面启动与旧版升级

| PowerShell | 行为 |
| --- | --- |
| `.\dist\media-vault.exe` 或 `.\dist\media-vault.exe desktop` | 打开或恢复当前配置的独立窗口 |
| `.\dist\media-vault.exe desktop -data D:\VaultProfile` | 使用另一个本机配置目录 |

- 子目录或文件无读取权限、被其他程序独占时，其他素材仍会同步。状态栏和 **管理目录** 分别显示跳过的目录、文件数量与原因，展开「查看跳过记录」可看前 8 条相对路径。暂时读不到的旧素材会保留索引和标注，计入目录角标，不计入本次已同步数量。恢复权限或解除占用后再点「扫描」。根目录整体不可读或断开时显示离线，保留上次索引。
- 看到 **旧版占用配置** 的提示时，请在旧版中选择「退出程序」，或在启动旧版的终端按 Ctrl+C，再启动新版。新版不会结束未知进程，也不会连接旧服务。旧的目录、索引、标注、扫描与监控偏好仍可用。原 `browser` 字段会被忽略，下次保存配置时自动移除。
- 看到 **无法加载桌面窗口** 的提示时，请安装或修复 Microsoft Edge WebView2 Evergreen Runtime，确认配置目录可写后重试。程序会先释放监听和配置锁，再显示 Windows 错误提示。没有浏览器回退。
- 使用 **旧快捷方式和脚本** 时，请去掉 `-web`、`-no-browser` 或 `serve` 启动参数。这些入口已移除。离线命令仍可使用，示例见 [Index and query](#index-and-query)。

### Desktop library

- The desktop profile lives in `%LOCALAPPDATA%\MediaVault`. It holds `folders.json`, one SQLite index per root, video caches, WebView2 user data and window placement in `window.json`. Moving the executable does not move the profile. Desktop mode does not import or modify old CLI databases. To reopen an old database with its annotations, use the CLI below.
- Choose local, non-overlapping folders outside the profile. A parent and child cannot be added together. Directory links and UNC paths are excluded. Choose a media subdirectory instead of a drive root containing the profile. **移除** detaches the root, retaining its local index, cached posters and annotations for reattachment at the same path. It never deletes original files.
- Changes are debounced per root. Up to two roots discover files in parallel and share two analysis slots. Watching retries offline roots and uses periodic scanning when system notifications are unavailable. Offline folders keep their last indexed records. Originals need the drive to be online. A successful scan removes stale index rows for files no longer present. Like CLI scans, normal incremental detection uses size and modification time.

### Browse and review

- **素材库** shows a paged masonry grid. Switch between all media, images and videos, change the preview size, or load more results. Press `/` to focus search. Use arrows to move through the grid or tree, Enter to select, and Left/Right to collapse or expand a branch. Combine text with an exact tag, minimum star rating and exact model. Reset clears all filters. The count with a trailing plus sign means more matches are available.
- **Details** open when you select a tile. Copy the full local path or positive Prompt, download the original Workflow JSON if present, and review generation settings. If clipboard access fails, select and copy the text manually. Edit one tag per line and choose a rating. Click the selected star again to clear it, then select **保存标注**. Only the index changes. Press Escape to close the drawer.
- **重复对比** separates exact and visually similar groups. Adjust the inclusive 0–64 Hamming distance for similar groups. Check individual candidates, then select **导出清理清单** to download `media-vault-review.json`. It contains absolute paths, digests, file sizes and match types for manual review. Marking and export never change originals. Moving an individual item from its detail panel requires a separate confirmation. Review marks are temporary. Export the list before closing or reloading the window. Save downloads outside the media tree.
- **Refresh** rereads the index. Use **管理目录** to scan or enable monitoring. A missing or changed original, a missing video poster or an unsupported WebView2 codec may leave a tile without a preview. Its indexed details remain available.

### Local access and single-file distribution

The executable embeds HTML, CSS, JavaScript and icons. It needs no web server installation, Node.js, CDN, external fonts or network service. Windows supplies SQLite. Optional local video tools are needed at scan time for posters. The index and generated video cache are separate user data. Keep the index writable and outside the media folder.

The Windows host uses a private IPv4 loopback connection to stream media and load the embedded UI. It generates a random session value at launch and attaches it to same-origin WebView2 requests in native code. The host publishes no URL or port file. Ordinary browser requests for the UI, previews, media, workflows and APIs receive HTTP 403 even if the address is known. Host and origin checks still apply. A Windows event restores the window without sharing a session value.

This protects the desktop interface from direct browser access. Protect the Windows account and local files separately. Anyone who can read the index, inspect the running process or access clipboard contents and exports may see private data.

PNG, JPEG and GIF previews are generated in memory on demand with a 512-pixel maximum edge. WebP, BMP and AVIF previews use the WebView2 decoder and may transfer the full image locally. The detail view requests the indexed original. Video playback depends on WebView2 codecs and supports byte ranges.

### Workbench performance

The desktop app reuses rendered JPEG previews by SHA-256 in an in-memory LRU cache limited to 32 MiB of JPEG buffers and 1,024 entries. Every request still checks the indexed path, file size and modification time. Use a verified rescan for changes that preserve both. The preview queue decodes one image at a time independently of background analysis. Unverified previews bypass the shared digest cache. Responses retain `Cache-Control: no-store`.

Gallery pages fetch only tile fields. Folded branches keep directory paths without constructing their child controls. The grid releases thumbnail sources beyond a 600 CSS pixel margin around the scroll area. Loaded tile metadata and buttons remain available for scrolling and keyboard navigation. Annotation refreshes reuse unchanged tiles. A duplicate report up to 8 MiB is reused for the same scan revision and threshold. Changing the threshold, committing a move or publishing a changed scan invalidates the match. At distances 1–7 the search tests candidates with an identical hash block and verifies the full Hamming distance. Other thresholds use exact buckets, a BK-tree or the all-connected case. Results retain the same connected-component semantics.

## Build and test

Use Go 1.25 or newer. CGO can stay disabled. Run `go mod download` once before building offline. The default Windows build uses the Go loader and COM bridge from go-webview2 and golang.org/x/sys. See the [embedded third-party notices](internal/workbench/static/notices.txt). The WebView2 Runtime is a system dependency for the native window only. Indexed commands target 64-bit Windows with the system `winsqlite3.dll` (SQLite 3.35+ with FTS5, tested on 3.43.2, amd64). The application loads it from the Windows system directory and tests FTS5 in memory. For video analysis install local `ffprobe` and `ffmpeg` with the libwebp encoder on PATH. These tools are optional and are not bundled.

```powershell
$env:GOPROXY = 'off'
$env:GOSUMDB = 'off'
gofmt -l .
go vet ./...
go test -count=1 ./...
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/ ./...
go test -run '^$' -bench 12000 -benchtime=100x -count=1 -p 1 ./catalog ./cmd/media-vault
go test -run '^$' -bench 'Benchmark(RenderPNG|Workbench12000)' -benchmem -benchtime=10x -count=1 ./internal/workbench
```

For deletion checks without windows, clear both native test switches in the current test process and use synthetic fixtures. The Node 22+ test drives the actual interaction modules with a minimal DOM and mocked HTTP. It does not check native layout or playback.

```powershell
$env:MEDIA_VAULT_BASELINE_EXE = $null
$env:MEDIA_VAULT_TEST_EXE = $null
go test -p 2 -count=3 -run '^TestTrash' ./catalog ./internal/workbench
node --test scripts/trash-ui.test.mjs
```

The release build sets the Windows GUI subsystem so double-clicking `dist/media-vault.exe` opens the app without a console flash. The release flags strip the symbol table and DWARF debug data. For debugging, keep `-H=windowsgui` and omit `-s -w`. The Windows suite builds a temporary executable, runs it in an isolated directory, checks rejection of retired modes, tests authenticated loopback requests and verifies saved annotations through CLI search. All fixtures are synthetic. The regular suite checks a 12,000-record index on supported Windows systems. Benchmarks measure queries on an open connection and CLI runs including opening the database and encoding JSON. They exclude process startup and fixture creation. See [ADR-001](docs/ADR-001-tech-stack.md) for platform and storage decisions.

### Background scan benchmarks

These commands use temporary synthetic libraries and never open a desktop window. Each catalog benchmark times a complete unchanged rescan of 800 entries, including index setup, file checks and the final commit. `BenchmarkStreamStartup` uses a flat PNG directory. `BenchmarkStreamRescan` covers PNGs in eight subdirectories two levels deep and a flat video library with 800 distinct cached posters. The video fixture measures cache checks without decoding media.

Compare `ns/op` for total time. `us/index` covers opening the scan database and loading the previous index. `us/checks` covers traversal and delivery up to the first nonempty publication. `us/first` is their sum. `us/min96` tracks the first publication covering at least 96 entries, normally 128. `BenchmarkIncrementalDiscovery` measures scanner callbacks at exactly 32 and 96 files without SQLite.

```powershell
go test -count=5 -run '^$' -bench '^BenchmarkStream(Startup|Rescan)$' -benchtime=10x ./catalog
go test -count=3 -run '^$' -bench '^BenchmarkIncrementalDiscovery$' -benchtime=6x ./scanner
```

### Optional interactive acceptance test

Both interactive tests below open real desktop windows and can take focus. The startup comparison opens 12 windows in sequence per run. Leave `MEDIA_VAULT_TEST_EXE` and `MEDIA_VAULT_BASELINE_EXE` unset during background work. The Go benchmarks and `TestStartupResources` run without displaying the workbench.

Run in an interactive Windows session with WebView2, Windows PowerShell and UI Automation. The test uses synthetic media and a temporary `LOCALAPPDATA`. It checks both launch paths, disabled old commands, HTTP denial, viewing and rating an image, same-window restoration, placement, close and in-app quit. It also checks native error dialogs and resource cleanup with a simulated legacy lock and an unusable WebView2 data directory.

```powershell
$env:MEDIA_VAULT_TEST_EXE = (Resolve-Path .\dist\media-vault.exe).Path
try { go test -count=1 -run '^TestNativeDesktop$' ./cmd/media-vault }
finally { Remove-Item Env:MEDIA_VAULT_TEST_EXE -ErrorAction SilentlyContinue }
```

### Optional startup comparison

Run this on an interactive Windows desktop with two trusted GUI builds. It creates 800 synthetic PNG files under temporary directories, indexes them once, warms each build, then alternates the launch order for five pairs. Only the isolated windows are closed. Compare the median of each metric for `base` and `opt`, excluding `warm-*`. Results depend on storage and WebView2 startup variance. Keep the desktop visible during measurement.

The comparison reports the first published batch alongside the grid, preview and total scan time. For builds supporting `MEDIA_VAULT_STARTUP_TIMING=1`, the test also reads the WebView2 milestones from redirected stderr after exit. Each number is milliseconds since process creation. Subtract `navigate` from `loaded` to measure navigation. This excludes the subsequent wait for visible cards. The option is off by default and writes no files.

Run `TestStartupResources` alone to time the first embedded document in a fresh process.

```powershell
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-startup.exe ./cmd/media-vault
$env:MEDIA_VAULT_BASELINE_EXE = (Resolve-Path -LiteralPath .\dist\media-vault.exe).Path
$env:MEDIA_VAULT_TEST_EXE = (Resolve-Path -LiteralPath .\dist\media-vault-startup.exe).Path
try { go test -count=1 -v -timeout 160s -run '^TestNativeStartupComparison$' ./cmd/media-vault }
finally { Remove-Item Env:MEDIA_VAULT_BASELINE_EXE,Env:MEDIA_VAULT_TEST_EXE }
go test -count=1 -v -run '^TestStartupResources$' ./internal/workbench
```

### Windows icon

Go links the included AMD64 and ARM64 icon resources automatically. The workbench uses the same artwork from `internal/workbench/static/mark.svg`. After changing the artwork, regenerate the two `.syso` files from a Visual Studio developer PowerShell with the Windows SDK, LLVM (`llvm-objcopy`) and Node installed. Pass the path to electron-builder's local icon bundle, then rebuild normally.

```powershell
.\scripts\windows-icon.ps1 -IconTool "path\to\icon-tool.js"
```

## Index and query

The release EXE runs as a GUI app. For interactive CLI output and synchronous execution, build a console copy with `go build -trimpath -o dist/media-vault-cli.exe ./cmd/media-vault` and use that filename in the examples below. Redirected output from the GUI build is also supported.

Run these PowerShell examples from the project directory, **outside your media folder**. Supply an existing parent directory for `-db`. All options go before positional arguments. Use `--` for a filename or a search term beginning with a dash.

```powershell
$vault = ".\dist\media-vault.exe"
& $vault scan -db library.db -ignore "drafts/" ..\media
& $vault search -db library.db -limit 20 "mountain 日落"
& $vault inspect -db library.db "renders/fern.png"
& $vault inspect -db library.db -tag landscape -tag favorite -rating 5 "renders/fern.png"
& $vault search -db library.db -tag favorite -min-rating 4 -model demo.safetensors
& $vault dedupe -db library.db -threshold 6
```

- **Scan** binds one database to one absolute source path. Use the same path spelling and repeat the ignore rules on every scan. A rescan loads the previous inventory automatically. Unchanged size and nanosecond mtime allow fingerprint reuse. Add `-verify` after a restore or any edit that may preserve both values. The index changes in one transaction after a successful scan. A concurrent scan with an obsolete revision is rejected.
- **Search** looks in relative paths, prompts, negative prompts, models, samplers, workflow and prompt graph JSON, and tags. Spaces between terms mean AND. Punctuation is tokenized by SQLite. Standard Latin words match whole tokens and consecutive Chinese characters match in order. FTS operators are treated as text. Search results are ranked, with ties ordered by asset ID. An empty query browses by path. Exact tag and model filters are case-sensitive. The default page size is 25. Use `-limit 1..500` and `-offset N`.
- **Inspect** returns one complete record including any original workflow and prompt graph. Use the root-relative path returned by search. An explicit list of `-tag` values replaces the tag set. Use `-clear-tags` to clear it. A rating from 1 to 5 sets stars and 0 removes the rating. Omitted fields are preserved. Annotations are stored only in the database. They are removed if a path disappears, is excluded, or its SHA-256 changes.
- **Dedupe** reports exact SHA-256 copies and similar images or videos. Only one representative per digest with a pHash enters the similarity graph. The inclusive Hamming threshold is 0–64, default 6. A group can contain a chain of close neighbors whose endpoints are farther apart. `redundant_bytes` counts the logical sizes of exact copies beyond one per digest. Hard links, compression and filesystem allocation can change actual disk savings. Similar groups are review candidates. No command removes media.

### Storage and output

Keep the database, its sidecars and `library.db.thumbs/` outside the source. Keep these local files and JSON output private. They can contain paths, previews, prompts and workflows. Use only databases and snapshots you trust. The application accepts a local database path, rejects links to database files, and checks the physical parent path against the source before indexing.

JSON goes to stdout. The scan snapshot includes root-relative paths, sizes, timestamps, SHA-256 digests, optional metadata and warning codes. Preserve 64-bit integer precision for `seed` and `mtime_ns` when parsing JSON. `hashed` and `reused` count file fingerprints. `removed` lists missing or newly excluded paths. Top-level `warnings` lists skipped relative paths with a `directory` flag and `permission_denied` or `file_busy` reason. `retained` identifies cached assets under those paths. These optional fields disappear after a fully readable scan. Search pages omit the raw graphs to keep results small.

PNG, JPEG and GIF files up to 64 MiB and 32 million pixels get 64-bit dHash and pHash values. Animated files use the default image or first frame. PNG text chunks can supply ComfyUI or Stable Diffusion generation settings. Unsupported or damaged files keep their fingerprint and warnings.

Indexed videos get duration in milliseconds, dimensions, FPS, and hashes of the first video keyframe. A WebP preview up to 320 pixels on either side is cached under `<db>.thumbs/<sha256>.webp`. Missing tools, timeouts or decoding failures retain available results and a warning. Incomplete analysis and missing previews are retried on the next indexed scan. Old previews can remain after an interrupted scan or a removal. The cache is disposable and can be regenerated with a rescan.

## Scan without a database

This mode works without SQLite or video tools. It fingerprints videos and analyzes images. Version 2 accepts version 1 snapshots from the same root. Use either `-previous` or `-db`. For UTF-8 redirection on Windows use PowerShell 7.4+ or cmd. The shell creates the output before scanning, so choose a **new** file outside the source and retain the last successful snapshot if a scan fails.

```sh
dist/media-vault scan -ignore "drafts/" -ignore "temp/**/preview*.png" ../media > first.snapshot.json
dist/media-vault scan -previous first.snapshot.json -ignore "drafts/" -ignore "temp/**/preview*.png" ../media > next.snapshot.json
```

Both modes skip links and accept repeated case-sensitive `-ignore` globs. A bare name or `*.png` matches at any depth. A path containing `/` is relative to the root. A trailing slash selects directories. A `**` component matches zero or more levels.

## License

[MIT](LICENSE)
