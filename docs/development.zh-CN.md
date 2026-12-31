**简体中文** | [English](development.md)　·　[中文首页](../README.md) · [系统架构](architecture.zh-CN.md) · [ADR-001](ADR-001-tech-stack.md)

# 开发、测试与发布

## 准备环境

在 Windows x64 上从仓库根目录运行下列 PowerShell 示例。建议使用 PowerShell 7.4+，以便将原生命令的 UTF-8 输出直接重定向到快照文件。

| 依赖 | 使用场景 |
| --- | --- |
| Go 1.25+ | 构建及 Go 测试。依赖版本由 [go.mod](../go.mod) 和 [go.sum](../go.sum) 固定 |
| 系统 `winsqlite3.dll`，SQLite 3.35+ 且支持 FTS5 | 桌面索引和 CLI 数据库模式。适配器覆盖 Windows amd64 与 arm64，主要验证目标为 amd64 |
| Microsoft Edge WebView2 Evergreen Runtime | 桌面窗口。无需另装前端服务器 |
| `ffprobe`、`ffmpeg` | 可选，用于本地视频探测和关键帧提取。生成封面需要 FFmpeg 的 `libwebp` 编码器 |
| Node.js 22.7+ | 运行内嵌 JavaScript 的测试，建议使用当前 22.x 补丁版。应用运行不需要 Node.js |

首次联网准备依赖可运行 `go mod download`。离线构建前先准备与 `go.mod` 一致的工具链和模块缓存，再设置 `GOTOOLCHAIN=local`、`GOPROXY=off`。缺少模块时需先补齐缓存。其他操作系统可使用不依赖 SQLite 的快照扫描，桌面模式仅支持 Windows。

## 构建

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-desktop.exe ./cmd/media-vault
go build -trimpath -o dist/media-vault-cli.exe ./cmd/media-vault
```

两个文件使用同一入口。桌面版采用 Windows GUI 子系统，双击不会额外弹出控制台。调试时可移除 `-s -w`。控制台版适合交互使用和同步脚本。构建到新的输出路径，保留上一份可运行程序。

需要人工检查时，使用 `desktop -data DIR` 指向可写的独立本机配置，并只添加测试媒体的副本。无参数启动会使用默认配置。已有实例会被唤醒。`serve`、`-web` 和 `-no-browser` 已移除。

## 命令行示例

在仓库的同级目录 `..\media` 中准备合成素材。下面假设其中有 `renders/fern.png`，示例搜索使用其 PNG 参数中的 `mountain` 和 `demo.safetensors`。可换成搜索结果中的相对路径和实际模型。数据库的父目录须已存在，且数据库、附属文件和缓存均须放在素材根之外。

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

- 只在命令前使用 `--lang en` 或 `--lang zh-CN`。命令选项放在位置参数前。以短横线开头的检索词或路径前加 `--`。JSON 结果写入标准输出，诊断和子命令帮助可能写入标准错误。脚本先检查退出码。
- `scan -db` 将一个库绑定到一个根。复扫沿用原路径和全部忽略规则。`-verify` 强制重新读取。`search` 默认每页 25 项，`-limit` 取 1–500，`-offset` 跳过已有结果。搜索摘要省略原始图数据，`inspect` 返回完整记录。
- `inspect` 的多次 `-tag` 替换整个标签集合，`-clear-tags` 清空。评分 1–5，0 清除。未传入的字段保持原值。标注只改数据库。`dedupe` 的阈值含边界，`redundant_bytes` 估算精确副本的逻辑体积，实际可释放空间还受硬链接、压缩及分配方式影响。
- `library.db.thumbs/` 保存可重建的封面。快照、数据库、搜索结果和导出的 JSON 可能包含路径、提示词和工作流，避免进入版本库或公开日志。

### 无数据库快照

沿用上面的 `$vault`。每次指定新的输出文件，保留上次成功结果。Shell 在扫描前创建文件。`-previous` 和 `-db` 互斥。此模式计算视频文件摘要，只对图像做内容分析。

```powershell
& $vault scan -ignore "drafts/" -ignore "temp/**/preview*.png" ..\media > first.snapshot.json
& $vault scan -previous first.snapshot.json -ignore "drafts/" -ignore "temp/**/preview*.png" ..\media > next.snapshot.json
```

`hashed` 和 `reused` 记录新计算与复用数量，`removed` 表示消失或被排除的路径。`warnings` 标明 `permission_denied` 或 `file_busy`，`retained` 记录因此保留的旧项。解析 `seed` 和 `mtime_ns` 时保留 64 位精度。只复用可信且同根的快照。

## 测试与性能

默认验证使用合成样本。先清除当前进程里的原生验收开关，以免触发可见窗口。格式和差异检查正常时没有输出。逐条检查命令退出码。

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

[测试脚本](../scripts)验证翻译键、占位符、清理错误、目录规则、整组授权、跨页清单和中断恢复。Go 测试覆盖真实 SQLite 查询、扫描、文件身份校验、删除与恢复、CLI 和启动流程。Windows 文件操作测试需要本地 NTFS 临时目录。

```powershell
go test -count=1 -v -run '^TestStartupResources$' ./internal/workbench
go test -run '^$' -bench '^BenchmarkSearch12000$' -benchtime=1x ./catalog
```

首条命令测内嵌资源，第二条在 12,000 项索引上执行查询基准。单次结果只适合检查能否运行。比较性能时固定数据集、磁盘、工具版本和缓存状态，分开记录首批、首张预览、发现及完整分析时间。

可选的 `TestNativeDesktop` 读取 `MEDIA_VAULT_TEST_EXE`。`TestNativeStartupComparison` 还需要 `MEDIA_VAULT_BASELINE_EXE`。两者会启动真实窗口，仅在专用交互式环境中使用。`MEDIA_VAULT_STARTUP_TIMING=1` 启用重定向到标准错误的 WebView2 时间点。常规无窗口回归不包含这些验收。

## 修改与分发

1. 脚本和样式由 `go:embed` 打包。增加脚本时同步更新 [资源路由](../internal/workbench/app.go) 与启动资源测试。修改文案时同步 [两份词表](../internal/workbench/static/locales)，保留占位符和错误码。切换语言后检查窄屏、焦点、草稿、已选项和风险提示。
2. 图标源为 [mark.svg](../internal/workbench/static/mark.svg)。更新时在配有 Windows SDK、LLVM、Node 和本地 electron-builder 图标工具的开发者 PowerShell 中运行 [windows-icon.ps1](../scripts/windows-icon.ps1)，用 `-IconTool` 指向对应脚本。检查 amd64 和 arm64 的资源对象。
3. 在干净源码上完成回归并生成独立候选文件。核对 Windows PE 子系统为 GUI（2）、目标架构、构建信息与 SHA-256。分发时附带 [MIT 许可证](../LICENSE) 和[第三方声明](../internal/workbench/static/notices.txt)。系统运行时和视频工具由使用者提供。

```powershell
go version -m .\dist\media-vault-desktop.exe
Get-FileHash .\dist\media-vault-desktop.exe -Algorithm SHA256
```

提交前检查新增文件、双语链接、示例和品牌素材。排除二进制、配置、真实媒体、索引、日志及本地协作状态。推送源码、创建版本标签、发布 Release 和设置 GitHub 分享封面是独立操作。

## 常见问题

| 现象 | 处理 |
| --- | --- |
| 配置被旧版占用 | 先正常退出旧版，检查快捷方式参数，再启动新版 |
| 窗口无法加载 | 修复 WebView2 Evergreen Runtime，并确认配置目录可写 |
| 系统 SQLite 缺少 FTS5 | 使用满足要求的 Windows 环境，或先做无数据库扫描 |
| 文件暂时不可读或视频缺封面 | 检查权限、占用、磁盘和工具路径，再重扫 |
| 恢复失败或待核对 | 重建缺失的原目录，移走同名冲突文件，检查忽略规则、原件及回收目录，再重扫。不要重复执行删除 |

[系统架构](architecture.zh-CN.md) · [技术选型](ADR-001-tech-stack.md) · [返回首页](../README.md)
