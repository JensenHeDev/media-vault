# media-vault 1/1 DONE
<!-- codex-relay-guard: 1e14ec13-4d2c-434c-a023-0a7e584ecf08 -->

## 当前进度

素材删除、撤销与恢复的编码、独立评审、修复、后台验证及独立打包已完成，未提交。后台验证完成后，用户追加授权使用临时配置与合成素材进行一轮可见窗口验收，现已通过。仅启动和关闭独立候选版，未切换或重启正式程序，未使用真实素材库或配置，未替换正式 EXE。后续测试继续在命令进程内清除 `MEDIA_VAULT_BASELINE_EXE` 和 `MEDIA_VAULT_TEST_EXE`。工作区本来就有大量未跟踪文件、已改的 .gitignore、README 和历史 relay.config.json，未重置、未运行接力。

- 独立候选版 `dist/media-vault-delete.exe`，Windows amd64 GUI，8,851,456 字节，SHA-256 `03674EFF4F72EEB7A3125EB5CF423A14FCDC320E7FE980BF2A59C300EE3C2064`。
- 正式版 `dist/media-vault.exe` SHA-256 仍为 `B8B402F36493A41A9BD8D3DAFBF17B5CD5819C58638152BE74DDDA5BF1C06007`。rescan、startup 和 before-optimization 的散列与下文一致。

## 已改文件

追加的可见验收只更新本文件，复用现有候选 EXE，未改源码或重新构建。以下为原开发阶段改动。

- `internal/workbench/static/{index.html,app.css,app.js,view.js,folders.js,review.js,trash.js}` 增加单项详情删除和 Delete 快捷键，显示完整路径、体积及可恢复说明，默认取消。防止误用编辑快捷键、丢失标注草稿、重复提交。支持即时撤销及侧栏「最近删除」跨重启恢复。移除失效卡片和重复标记，按原筛选及分页范围刷新目录、统计和结果。
- `internal/workbench/{app,asset,manager,folders,cache,timing,trash,trash_windows,trash_other}.go` 注册仅桌面端使用的列表、删除、恢复接口。校验已登记目录、已完成的摘要和版本，同一文件句柄重读 SHA-256 并执行不可覆盖改名。只允许本机 NTFS 普通文件，拒绝目录链接、重解析点、别名、硬链接、只读和占用冲突。移动与扫描按库互斥，监控事件延后合并，移动更新计数与目录版本，保留上轮性能读数。内存预览移出缓存，按摘要共享的视频封面保留，已删除路径不能再访问。
- `catalog/trash.go` 按需增加 media_trash 表，持久化操作意图、文件身份、原始工作流字节及标注，统一维护素材、FTS 和修订号。恢复只接受目录及记录 ID。异常中断后在扫描清理前核对磁盘状态，只修正索引。无法核实时保留意图和原记录，提示待核对，修复可访问性后重扫。文件系统和 SQLite 没有跨介质原子提交保证。
- `scanner/{scanner,ignore}.go` 复用实际支持格式和文件及祖先目录忽略规则。新增或更新 `catalog/trash_test.go`、`internal/workbench/{trash_windows,trash_safety_windows,trash_concurrency_windows,startup}_test.go`、`scanner/scanner_test.go`、`scripts/trash-ui.test.mjs`、README.md、docs/ADR-001-tech-stack.md 和本文件。
- 文件移入本库 `.media-vault-trash/<随机编号>.mvtrash`，不自动清空、不释放空间、不进入 Windows 回收站。恢复依赖原库、原回收文件与本机索引。请一并备份。目录解绑后重新添加相同路径可查看。原文件夹缺失需先重建，同名冲突需先移走冲突文件并重扫。无永久删除、批量删除或 CLI 删除功能。

### 初测后的独立评审与修复

1. 文件系统身份与路径安全。跨目录移动在 FAT 等文件系统上可能改变文件 ID，现于移动前限定本机 NTFS，逐级固定目录并核对最终路径。补充 DOS 设备名、双向文本控制字符显示、恢复目标联接点和同名保护。
2. 中断与并发。原父目录消失曾会阻止确认已移入回收目录的文件。现按实际端点核对并持有句柄至索引提交。补上已有索引临时打不开后重试的核对步骤，待核对期间禁止覆盖标注、清理旧记录和后续移动，显示待核对文件。验证恢复期间出现的新同名文件仍保留。
3. 界面与索引。修复重复刷新可能打断用户请求、晚到的详情或重复报告重新生效、历史扫描速率随删除变化，以及使用预览格式表导致 RAW、TIFF 和部分视频无法删除的问题。恢复改按记录 ID 查询，避免为单项加载所有删除记录。

## 验证结果

Windows amd64，Go 1.27.5，Node 22.23.1。离线 GOPROXY=off、GOSUMDB=off、GOTOOLCHAIN=local、GOVCS=*:off、GOMAXPROCS=4，Go 命令低于正常优先级，并行上限 2。CGO 关闭，无可用 gcc，未运行 -race。

- `go test -p 2 -count=1 ./...` 全部 10 包通过。修复后 `go test -p 2 -count=3 ./catalog ./internal/workbench -run '^TestTrash'` 12 个专项测试连续 3 次通过。覆盖图片、视频、预览、重复报告、标注和工作流、陈旧摘要、恶意路径、同名冲突、同长度同时间篡改、联接点、占用、监控、并发重复请求、改名前后中断以及无法核对后的重试。
- `go vet -p 2 ./...`、`gofmt -l .`、7 个内嵌 JS 模块的 `node --check`、`node --test scripts/trash-ui.test.mjs`、`git diff --check` 通过。Node 测试在最小模拟 DOM 和模拟 HTTP 下执行真实前端交互代码，未覆盖原生窗口布局、真实播放器释放句柄及真实库。
- `go build -p 2 -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-delete.exe ./cmd/media-vault` 成功。读取 PE 文件头确认 amd64、GUI 子系统 2，核对构建信息与文件哈希。初次后台构建时未启动候选版。

### 追加的可见窗口验收 · 通过

- 核对候选 EXE 哈希后，以 `desktop -data` 和子进程隔离的 LOCALAPPDATA 指向全新临时配置，单独的合成库含 53 张 PNG 和 1 段 24 秒、480×270、15 fps 无声 H.264 视频。启动扫描开启，监控关闭。按候选 PID、窗口类和句柄限定 Windows UI Automation，不发送全局键鼠输入。窗口宽度为 1380、780 和 1280 像素，均高 760 像素。
- 图片类型筛选后加载第二页，选第 50 张。核实取消默认焦点、取消保留原件、未保存评分阻止删除、保存 4 星后删除、图片数 53 → 52 和卡片移除。重启候选版后窄窗口打开最近删除，制造同名冲突，确认拒绝覆盖且两份内容未变。移开合成冲突文件后恢复，原件哈希和 4 星均正确。再次删除和即时撤销后，筛选及已加载的第二页保留。
- 视频播放时自动化时间进度条读数保持 0，改用仅针对测试窗口的 PrintWindow 内存采样交叉核对，播放器画面内部出现 19 次明显变化，播放按钮已切换为暂停。播放中确认删除未遇占用，视频结果归零，撤销后文件和播放器返回。未保存屏幕截图。自由文本搜索输入首次回读与预期不一致，后续验证用图片及视频类型筛选，未将自由文本搜索计为通过。
- 最终临时库 54/54 文件与生成时 SHA-256 一致，回收目录和界面最近删除均为空。各候选窗口正常退出，退出码 0，未残留候选进程。正式版前后 PID、主窗口句柄、EXE 哈希均不变。自动审批策略拒绝递归清理临时验收目录，未绕过限制，`%TEMP%\mv-visible-6e784bb97b5a007e4381f1` 留有约 10.1 MiB 的隔离配置与合成文件。

## 下一步清单

本轮可见删除验收完成，无剩余必跑检查或自动接力阶段。保留候选版，后续默认仅后台测试。若另行安排可见搜索输入排查、真实库验收或正式切换，须先取得相应授权。不要扩大临时目录清理范围。

---

# media-vault · Windows 已有索引的完整增量扫描提速 · DONE

## 当前进度与前台约束

本阶段开发、后台验证和独立打包完成，未提交。用户只允许后台测试。未启动 WebView2 可见测试，未切换窗口、重启或替换正式程序，未接触真实库与配置。后续继续在测试命令进程内清除 `MEDIA_VAULT_BASELINE_EXE` 和 `MEDIA_VAULT_TEST_EXE`，避免可见测试意外执行。旧工作区已有未跟踪文件及历史 `relay.config.json`，未重置、未运行接力。

- 候选版 `dist/media-vault-rescan.exe`，Windows amd64 GUI，8,751,104 字节，SHA-256 `AE4A6E9A43E0A4A0B11E623027BE05B5A7178F89C7AC59332C90BEB49150B47E`。
- 正式版 `dist/media-vault.exe` SHA-256 仍为 `B8B402F36493A41A9BD8D3DAFBF17B5CD5819C58638152BE74DDDA5BF1C06007`。上阶段 `dist/media-vault-startup.exe` 和旧版备份的散列也与下文一致。

## 已改文件

- `scanner/stream.go` 在每批 32 项内对连续至少 3 个同子目录文件共用固定根下打开的父目录句柄，打开失败回退完整相对路径。改用 3 路动态领取任务。仍逐项 Lstat，待检查结束和句柄关闭后按原顺序回调。CLI 扫描逻辑未改。
- `catalog/stream.go`、`catalog/enrich.go` 对至少 96 个可复用视频摘要，在首批发布后按需分段枚举一次封面目录。每次至多 128 项，最多查看与可复用摘要数相同的目录项。仅标记匹配的普通文件且至少 20 字节，未命中和枚举失败仍逐文件检查，补全阶段仍重新核对。标记只用于本轮发现，若在枚举后删除某个已标记封面，下轮扫描会重新判断。
- `catalog/discovery.go`、`catalog/read.go` 由 SQLite 直接返回视频标志，减少逐行字符串复制，保留列顺序、路径排序与一致读事务。
- `scanner/busy_windows_test.go`、`catalog/stream_test.go` 覆盖根目录及嵌套目录独占、封面缺失、过小、目录伪装、孤立项、取消、校验和缓存目录不可用。`catalog/startup_bench_test.go` 新增多层图片、已缓存视频完整扫描基准，核对计数、警告和补全工作量。更新 README.md、docs/ADR-001-tech-stack.md 及本文件。

## 验证结果

Windows amd64，Go 1.27.5，离线 GOPROXY=off、GOSUMDB=off、GOTOOLCHAIN=local、GOVCS=*:off。后台命令降低优先级，GOMAXPROCS=4，构建并行上限 2。未启用 CGO，未跑 -race。

- `go test -p 2 -count=1 ./...` 全部 10 个包通过。独占、发现顺序与取消、缓存封面、索引、批次与权限恢复测试另复跑 3 次通过。`go vet -p 2 ./...`、`gofmt -l .`、6 个 JS 模块的 node --check、git diff --check 通过。
- `go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-rescan.exe ./cmd/media-vault` 成功，检查 PE 架构及 GUI 子系统通过。已清理本阶段生成的 50 个临时基准、源码副本与日志文件。
- 使用改动前的工作区源码和最终源码各编译独立 Go 测试程序，用相同基准代码在临时合成库上按 AB、BA、AB、BA、AB 顺序跑 5 对，每组 10 次，每个场景 800 项。表中为每组平均耗时的中位数，单位 ms。基准覆盖完整 catalog.Stream 调用，含打开索引、属性检查和最终提交。测试场景无文件变化、无补全任务，视频使用合成索引和各自独立的封面占位文件，无解码。与下文包含 WebView2 启动竞争的计时口径不同。

| 场景 | 完整扫描改前 → 改后 | 降幅 | 更快组数 | 首批改前 → 改后 |
| --- | ---: | ---: | ---: | ---: |
| 平铺 PNG | 33.295 → 31.214 | 6.25% | 4/5 | 4.685 → 4.769 |
| 两层 8 个子目录 PNG | 63.289 → 36.058 | 43.03% | 5/5 | 6.194 → 4.828 |
| 平铺已缓存视频 | 46.988 → 33.747 | 28.18% | 5/5 | 8.354 → 7.226 |

平铺图首批中位数慢 0.084 ms，未证实该场景首批提速。各场景完整扫描分配次数中位数分别为 27,120 → 23,842、31,326 → 23,764、56,739 → 51,283。扩大发现检查批量没有稳定收益，未采用。实际素材库、首次导入、重新解码及可见窗口未测，不能外推上述百分比。

## 下一步清单

本阶段没有未跑完的必做检查，没有剩余自动接力阶段。保留独立候选版。只有用户明确允许前台操作或正式切换后，再安排真实库与窗口验收。后台复测命令见 README 的 Background scan benchmarks，严禁误用下方的可见验收命令。

---

# media-vault · WebView2 启动与首批发现优化 · DONE

## 当前进度与用户约束

用户明确要求操作不能影响前台。默认只做后台检查，禁止自动运行可见的 WebView2 启动测试、切换窗口、重启或替换正在使用的程序。需要可见窗口时先征得用户同意。后续在运行普通测试前清除当前命令进程的 MEDIA_VAULT_BASELINE_EXE 和 MEDIA_VAULT_TEST_EXE，避免误触发可见测试。本轮可见测试已停止，已核实仅原正式版实例在运行。没有改动原配置、真实库或正式 EXE。

本阶段完成，未提交。候选版 `dist/media-vault-startup.exe` 为 Windows amd64 GUI，8,745,472 字节，SHA-256 `EA7F42E9B4F990DD67EDB6A547D61AE4023099846C32C1BD90F3E00B34000CA9`。正式版 `dist/media-vault.exe` SHA-256 仍为 `B8B402F36493A41A9BD8D3DAFBF17B5CD5819C58638152BE74DDDA5BF1C06007`。保留 `dist/media-vault-before-optimization.exe`。工作区此前已有大量未跟踪文件，未重置或执行历史 relay 配置。

## 已改文件

- `internal/workbench/app.go` 给固定内嵌资源直接设置 MIME 类型，避免首个页面请求触发 Windows 注册表遍历。仍使用 ServeFileFS，保留原有认证、同源限制、CSP 和 no-store。新增 `internal/workbench/startup_test.go` 检查全部内嵌资源的响应类型。
- `cmd/media-vault/{serve.go,desktop_windows.go,window_windows.go,webview_windows.go}` 增加 WebView2 请求、环境、控制器、导航开始和完成时间。仅在显式开启 MEDIA_VAULT_STARTUP_TIMING=1 时，于退出时向 stderr 输出毫秒数，不含地址或素材信息。`cmd/media-vault/{launch_windows_test.go,startup_windows_test.go}` 验证默认静默及可选数值输出，并在原生对比中读取首批和分段时间。
- `catalog/{discovery.go,read.go,write.go,stream.go,enrich.go}` 在同一个读事务内直接建立旧文件和视频复用映射，读取版本及待处理路径，避免生成完整的临时素材数组。流式发现首批上限从 96 调为 32，此后仍为 96，保留 250 ms 超时、16 项补全批次和 Windows 最多 4 路文件属性检查。CLI 完整快照保留不变。
- `catalog/{inventory_bench_test.go,startup_bench_test.go,stream_test.go,sync_test.go}`、`scanner/stream_test.go` 覆盖批次、顺序、待处理记录、视频分析缓存、校验模式及计时。更新 `README.md`、`docs/ADR-001-tech-stack.md` 和本文件。

## 验证结果

- 离线 GOPROXY=off、GOSUMDB=off、GOTOOLCHAIN=local、GOVCS=*:off。最终限制并行度，`go test -p 2 -count=1 ./...` 全部 10 包通过，`go vet -p 2 ./...`、`gofmt -l .`、6 个 JS 模块语法检查、`git diff --check` 通过。启动计时和清理测试、批次与视频缓存测试分别复跑 5 次通过。CGO 关闭，未运行 -race。第一次全量检查误包含 dist 的临时 Go 性能样本，已清除全部 24 个中间构建及实验文件后复跑通过。
- 构建使用 `go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-startup.exe ./cmd/media-vault`。未做真实库重启或新版完整可见交互冒烟测试。
- 800 张合成 PNG，临时配置和已有索引。正式版与最终候选版交替启动 3 组，每组各预热一次后各 5 次，共 15 对，全部通过。中位数首批 11 → 8 ms，15 对均更快。首屏及首张预览均为 589 → 563 ms，首屏 10 对更快，范围 549–655 与 526–666 ms。完整扫描 60 → 64 ms，候选版慢 4 ms，未证明总吞吐提高。不可外推到真实库。候选版的环境、控制器、导航完成中位时刻分别为进程创建后 57、400、478 ms。正式版没有原生分段输出。
- 单独验证 MIME 变更，5 次新进程首次处理首页由 37–44 ms 降至均小于 1 ms。只加入计时的基线和只优化 MIME 的构建交替各 5 次，导航阶段中位耗时 105 → 81 ms。预加载首个目录请求无稳定收益，已撤回该试验。
- `BenchmarkStreamStartup` 在 800 个未变文件上各 5 组，每组 10 次。中位数索引准备 4.02 → 3.14 ms，检查到首批发布 3.38 → 1.42 ms，首批总计 7.53 → 4.37 ms。新首批最多 32 项，旧首批最多 96 项。新版通常在第二次发布覆盖 128 项，达到至少 96 项的中位时间为 7.04 ms。各分项中位数不一定相加等于总计。12,000 项旧库读取分配约 10.63 → 7.05 MB/次。
- 检查并发数时，6、8 路比 4 路更慢，3 路没有稳定优势。额外的 3 路候选窗口实验按用户前台要求中止，未采纳，未计入上述样本。已停测试进程。自动审批策略拒绝递归删除中止测试的临时目录，系统临时区可能留有一份合成测试库及其隔离 WebView2 配置。不要扩大清理范围。

## 下一步清单

本阶段无挂起的必跑检查，无需启动旧接力。保留正式版和候选版分离。如继续提速，先用后台合成库和固定工作量对比完整扫描波动及视频较多时的属性、封面检查。不要自动弹窗复测。可见验收及正式切换均等待用户明确同意。

---

# 历史记录 · 优化版切换与真实库验收 · DONE

## 当前进度

已正常关闭原实例，退出码 0。核实程序映像、主窗口类、原配置和两份 SHA-256 后，将优化版原子替换到正式文件名，保留旧包。已用原有配置启动正式版并完成真实库启动增量扫描。窗口响应正常，素材墙、排序控件及计时均可见，查看管理目录后返回素材墙。监控已恢复。复核时应用只有本机回环监听和连接。

- 当前正式版 `dist/media-vault.exe`，Windows amd64 GUI，8,742,912 字节，SHA-256 `B8B402F36493A41A9BD8D3DAFBF17B5CD5819C58638152BE74DDDA5BF1C06007`。
- 可回退的旧版 `dist/media-vault-before-optimization.exe`，8,734,208 字节，SHA-256 `38FCB34CF83E27B05BCCA6F539252F63EC571A365B42631FB8A21887C3B00206`。
- 本阶段变动为以上两个文件和本交接文档。原 `dist/media-vault-optimized.exe` 已改用正式文件名。未改源码、偏好或真实素材，未清理旧版备份。未启动历史接力任务。

## 真实库验证结果

相同配置、1 个本机目录、790 项。比较前次旧版启动记录与此次新版启动记录，各 1 次。均为已有索引的增量扫描，没有待补全项。仅记录匿名汇总数据。窗口底栏及管理目录数据一致，关闭面板后再次核对无变化。未重启多次或额外触发重扫。

| 指标 | 旧版 | 优化版 | 变化 |
| --- | ---: | ---: | ---: |
| 扫描耗时 | 298 ms | 225 ms | 减少 73 ms，24.5% |
| 平均扫描速度 | 2,650 项/秒 | 3,518 项/秒 | 增加 868 项/秒，32.8% |
| 首批发现 | 42 ms | 57 ms | 增加 15 ms，35.7% |
| 发现耗时 | 298 ms | 225 ms | 减少 73 ms |
| 发现速度 | 2,655 项/秒 | 3,518 项/秒 | 提高 32.5% |
| 首屏 | 553 ms | 530 ms | 减少 23 ms，4.2% |
| 首张预览 | 594 ms | 530 ms | 减少 64 ms，10.8% |
| 首屏到首张预览间隔 | 41 ms | 0 ms | 同一次绘制采样已可见 |

首批之后到扫描完成从 256 ms 缩短至 168 ms，节省 88 ms，抵消首批增加的 15 ms 后净省 73 ms。Windows 进程创建时间显示 WebView2 浏览器约 +74 ms、渲染进程约 +341 ms。首屏和首张预览为可见区域的绘制帧近似时间。扫描独立计时并与窗口初始化重叠。单次对比受缓存、负载与调度影响，不能据此断定首批退化的原因或稳定幅度。

## 前一阶段已改文件

- `cmd/media-vault/desktop_windows.go` 在配置锁和本机监听就绪后并行打开索引、启动 WebView2。服务退出及索引关闭后才释放配置锁，启动错误取消窗口。
- `internal/workbench/{app,folders}.go` 复用图库分页逻辑，为初次目录 GET 请求附带最多 48 条默认卡片。先取目录版本再查询卡片，普通轮询不附带卡片。查询失败可回退到常规加载。
- `internal/workbench/static/{index.html,app.js,folders.js,view.js}` 预载模块，默认视图先布局卡片并优先请求第一张卡片的预览，目录树与筛选统计并行加载。空库发现首秒缩短轮询间隔。保留双动画帧计时、筛选、取消和滚动逻辑。
- `scanner/{scanner,stream}.go` Windows 流式发现为已有文件按 32 项分批，在固定的根目录内最多 4 路并发 Lstat，等待检查结束后依序调用消费者。未跳过占用或权限检测，未改变普通 CLI Scan 的哈希逻辑。
- `scanner/{stream,busy_windows}_test.go`、`internal/workbench/manager_test.go`、`cmd/media-vault/{launch_windows,native_windows,startup_windows}_test.go` 增加混合文件顺序、取消、文件占用、分页、多库、启动错误、基准和可选原生 A/B 测试。README.md 含复跑步骤。保留已有工作区改动，没有提交、重置或执行历史接力配置。

## 前一阶段离线验证结果

离线使用 GOPROXY=off、GOSUMDB=off、GOTOOLCHAIN=local、GOVCS=*:off。没有下载依赖。go test -count=1 ./... 共 10 个包通过，go vet ./...、gofmt -l .、6 个 JS 模块语法检查、git diff --check 通过。扫描顺序、取消和占用测试复跑 10 次，窗口启动和失败清理复跑 5 次，全部通过。环境 CGO 关闭，无可用 gcc，未跑 -race。

- 构建命令为 `go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-optimized.exe ./cmd/media-vault`。设置 MEDIA_VAULT_TEST_EXE 对该包运行 TestNativeDesktop 通过，覆盖计时、预览、标注、后台恢复和退出。
- BenchmarkIncrementalDiscovery 在 800 项合成库各测 3 组、每组 6 次。扫描器发现中位值从 54.86 ms 降至 35.96 ms，下降 34.4%。
- TestNativeStartupComparison 在同一隔离配置和同一 800 项合成库中逐版预热后交替启动，各 5 次，全部通过。下面依次为两版各指标中位数。首屏从 584 到 553 ms，下降 5.3%。首张预览从 630 到 553 ms，下降 12.2%。完整增量扫描从 71 到 57 ms，下降 19.7%。平均扫描速度从 11,327 到 13,979 项/秒，提高 23.4%。首屏范围基线 543–633 ms、优化版 537–580 ms，有重叠。不可由此推算真实库提速。首屏及预览仍以 WebView2 可见区域和帧回调估算。
- 初次对比测试用相对名称定位卡片超时，已改为匹配临时合成库的完整无障碍名称。最终对比通过，未输出素材路径。测试均使用临时目录和合成数据。

## 下一步清单

本次切换和实测已完成，无挂起检查。保留原版备份。如用户后续要求继续优化，先在可重复条件下分开测量打开旧索引、首批文件属性检查和首批发布的时间，再判断首批 15 ms 差异是否稳定。复跑合成库对比时，基线变量指向上面的旧版备份，候选变量指向当前正式版。无需启动历史 relay.config.json。
