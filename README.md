<div align="center">

<strong>简体中文</strong> &nbsp;|&nbsp; <a href="README.en.md">English</a>

<p>
  <a href="https://github.com/JensenHeDev/media-vault/tree/main"><img height="23" src="https://img.shields.io/badge/GitHub-main-644bc4?style=for-the-badge&amp;logo=github" alt="GitHub · main" /></a>
  <a href="asset/asset.go"><img height="23" src="https://img.shields.io/badge/Snapshot-v2-9561d1?style=for-the-badge" alt="JSON snapshot v2" /></a>
  <a href="docs/development.zh-CN.md"><img height="23" src="https://img.shields.io/badge/Desktop-Windows-1675bf?style=for-the-badge" alt="Windows desktop" /></a>
  <a href="go.mod"><img height="23" src="https://img.shields.io/badge/Go-1.25%2B-087e99?style=for-the-badge&amp;logo=go&amp;logoColor=white" alt="Go 1.25+" /></a>
  <a href="https://github.com/JensenHeDev/media-vault/stargazers"><img height="23" src="https://img.shields.io/github/stars/JensenHeDev/media-vault?style=for-the-badge&amp;color=f6b93b&amp;label=Stars" alt="GitHub Stars" /></a>
  <a href="LICENSE"><img height="23" src="https://img.shields.io/badge/License-MIT-188269?style=for-the-badge" alt="MIT License" /></a>
</p>

<img src="docs/assets/branding/mv-hero-banner-zh.jpg" width="100%" alt="Media Vault 本地 AI 素材库，浏览图片与视频，查找提示词与工作流，对比重复素材" />

</div>

# Media Vault · 本地 AI 素材库

上周生成的那张图，提示词里有「雪山」，文件名却只剩一串数字。在 Media Vault 里搜「雪山」，就能从已收录的提示词中找到它，打开详情，还能导出图片里保存的 ComfyUI 工作流。

Media Vault 是一款离线运行的 Windows 桌面工具，内置命令行。把分散在多个硬盘上的图片和视频放到同一个视图里浏览，原件留在原目录。扫描、搜索和重复对比都在本机完成。

[快速开始](#快速开始) · [搜索与筛选](#搜索与筛选) · [清理与恢复](#清理与恢复) · [命令行](#命令行) · [系统架构](docs/architecture.zh-CN.md) · [开发指南](docs/development.zh-CN.md)

## 快速开始

使用 **Windows x64**、Go 1.25 或更新版本，在仓库根目录打开 PowerShell。首次构建需要准备 [Go 模块依赖](go.mod)。

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/media-vault-desktop.exe ./cmd/media-vault
```

1. 双击 `dist\media-vault-desktop.exe`。桌面端使用系统 WebView2 和带 FTS5 的 SQLite 3.35+。HTML、脚本与图标都在 EXE 内。
2. 点 **选择文件夹**，按住 Ctrl 可以多选，也可以点 **输入文件夹路径**。选中父目录就会包含子目录。建议用一份素材副本试用。
3. 首批文件出现后就能浏览。指纹、提示词、尺寸和视频封面随后补齐。需要视频时长与封面时，请把 `ffprobe` 和 `ffmpeg` 加入 PATH，再启动程序并重扫。
4. 在 **目录与设置 → 偏好设置 → 界面语言** 选择简体中文、English 或跟随系统。切换立即生效，保留当前筛选和编辑草稿。

> 首次使用跟随系统，旧配置缺少语言字段时保留中文。Windows 原生文件夹选择器沿用系统语言。程序支持转入后台，关闭主窗口会退出。

## 搜索与筛选

| 想做什么 | 操作 |
| --- | --- |
| 找回一张图的生成参数 | 按 `/`，搜索文件名、提示词、模型、标签或工作流中的词。打开详情，复制提示词或导出可用的工作流 JSON。 |
| 挑出某天的大文件 | 输入 `date:2026-01-01 size:>10MB`。日期按本地修改时间计算，大小按 1024 进制换算。 |
| 浏览短视频 | **时长最短** 和 **时长最长** 只改变次序。两种排序都把已知时长排在前面，图片和时长未知项排在后面。 |
| 筛出不到 3 秒的片段 | 在 **视频时长** 选 **小于 3 秒**。结果只含已分析且时长大于零的视频，正好 3 秒的会被排除。自定义上限支持秒和分钟。 |
| 给候选素材打分 | 在详情里每行输入一个标签，点星标，再点 **保存标注**。标签与评分保存在索引中。 |

PNG 可携带 ComfyUI 节点图、工作流及 Stable Diffusion 参数。可提取的内容取决于原文件。图片解码、视频封面和播放支持见[媒体分析](docs/architecture.zh-CN.md#媒体分析)。

## 清理与恢复

先在 **重复对比** 里确认哪些文件可以删。**完全相同** 按 SHA-256 分组，可按目录优先级和保护规则预览批量标记，自动规则至少留一份。**视觉相似** 只提供人工复核线索。视频用关键帧比较，不能据此断定整段相同。标记和导出清单都不会改动原件。

- **核对范围。** Ctrl+A 只选已加载且完成指纹的素材。**选择全部筛选结果** 会跨页固定清单，跳过分析中素材。确认框支持逐项预览和排除。整组清理需要单独确认。
- **保留恢复机会。** **移到最近删除** 把原件移入同一库的 `.media-vault-trash/`，仍占磁盘空间。可立即撤销，或从 **最近删除** 恢复。恢复不会覆盖同名文件。
- **永久删除不可撤销。** 操作跳过 Windows 回收站。永久删除 50 项及以上或清空最近删除需要额外确认。每批最多 20,000 项，且请求不超过 16 MiB。仅支持本机 NTFS 上符合条件的普通文件。

请一并备份素材、回收目录和 `%LOCALAPPDATA%\MediaVault` 中的对应索引。移除媒体目录仅解除关联。重扫成功后，消失或被新规则排除的路径会失去索引中的标注。出现「待核对」时请先检查磁盘与原路径，再重扫。[查看恢复流程与限制](docs/architecture.zh-CN.md#清理与恢复)

## 命令行

在仓库外准备 `..\media` 素材目录，索引放在素材目录之外。下面构建控制台版本，便于查看输出。`dedupe` 只生成报告。

```powershell
go build -trimpath -o dist/media-vault-cli.exe ./cmd/media-vault
$vault = ".\dist\media-vault-cli.exe"
& $vault --lang zh-CN help
& $vault scan -db library.db ..\media
& $vault search -db library.db -limit 20 "mountain"
& $vault dedupe -db library.db -threshold 6
```

`--lang zh-CN` 或 `--lang en` 放在命令前。帮助和可读提示可切换语言，参数名称、用户内容与 JSON 字段保持原样。快照徽章的 v2 指 JSON 格式版本。[查看快照、增量扫描和标注示例](docs/development.zh-CN.md#命令行示例)

## 项目资料

[系统架构](docs/architecture.zh-CN.md) · [开发、测试与发布](docs/development.zh-CN.md) · [技术选型 ADR-001](docs/ADR-001-tech-stack.md) · [MIT 许可证](LICENSE) · [第三方声明](internal/workbench/static/notices.txt)

分享封面（1280 × 640） · [简体中文](docs/assets/branding/mv-social-preview-zh.png) · [English](docs/assets/branding/mv-social-preview-en.png)
