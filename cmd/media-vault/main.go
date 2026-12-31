// Command media-vault provides a Windows desktop library and offline indexing commands.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/scanner"
)

const usage = `usage: media-vault [--lang en|zh-CN] [COMMAND] [options]
  (no arguments)  launch the multi-folder desktop library
  desktop [-data DIR]
  scan    [-verify] [-ignore pattern]... [-previous snapshot.json | -db FILE] ROOT
  search  -db FILE [-tag TAG] [-model NAME] [-min-rating 0..5] [-limit N] [-offset N] [TEXT...]
  dedupe  -db FILE [-threshold 0..64]
  inspect -db FILE [-tag TAG ... | -clear-tags] [-rating 0..5] RELATIVE_PATH
Run 'media-vault COMMAND -h' for details.`

var errProfileBusy = errors.New("此配置已被占用，无法唤醒桌面窗口。请稍后重试。如有旧版 Media Vault 正在运行，请在旧版中选择「退出程序」，或在启动它的终端按 Ctrl+C，然后重新启动新版。")
var errDesktopWindow = errors.New("无法加载桌面窗口。请安装或修复 Microsoft Edge WebView2 Evergreen Runtime，确认配置目录可写后重新启动。")

// Language is per invocation. Never localize flag names, paths or JSON fields.
type cliLanguage string

func (l cliLanguage) text(en, zh string) string {
	if l == "zh-CN" {
		return zh
	}
	return en
}

func (l cliLanguage) help() string {
	return l.text(usage, `用法: media-vault [--lang en|zh-CN] [命令] [选项]
  无参数        打开多目录桌面媒体库
  desktop     [-data DIR]
  scan        [-verify] [-ignore PATTERN]... [-previous FILE | -db FILE] ROOT
  search      -db FILE [-tag TAG] [-model NAME] [-min-rating 0..5] [-limit N] [-offset N] [TEXT...]
  dedupe      -db FILE [-threshold 0..64]
  inspect     -db FILE [-tag TAG ... | -clear-tags] [-rating 0..5] RELATIVE_PATH
使用 media-vault --lang zh-CN 命令 -h 查看选项。`)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if err != nil {
		if len(os.Args) == 1 || errors.Is(err, errDesktopWindow) || errors.Is(err, errProfileBusy) {
			launchError(err)
		}
		fmt.Fprintln(os.Stderr, "media-vault:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return desktop(ctx, nil, stderr)
	}
	lang := cliLanguage("en")
	if args[0] == "--lang" {
		if len(args) < 2 || (args[1] != "zh-CN" && args[1] != "en") {
			return errors.New("--lang: en | zh-CN")
		}
		lang = cliLanguage(args[1])
		args = args[2:]
		if len(args) == 0 {
			args = []string{"help"}
		}
	}
	usage := lang.help()
	switch args[0] {
	case "-h", "--help", "help":
		_, err := fmt.Fprintln(stdout, usage)
		return err
	case "desktop":
		if lang == "zh-CN" && len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
			_, err := fmt.Fprintln(stderr, "用法: media-vault desktop [-data DIR]\n  -data DIR  本地桌面配置目录")
			return err
		}
		return desktop(ctx, args[1:], stderr)
	case "scan":
	case "inspect", "search", "dedupe":
		return query(ctx, args, stdout, stderr, lang)
	default:
		return fmt.Errorf(lang.text("unknown command %q\n%s", "未知命令 %q\n%s"), args[0], usage)
	}

	var opts scanner.Options
	flags := flag.NewFlagSet("scan", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, usage)
		flags.PrintDefaults()
	}
	flags.BoolVar(&opts.Verify, "verify", false, lang.text("rehash and reanalyze all selected files", "重新计算所有选中文件的摘要并分析"))
	flags.Func("ignore", lang.text("exclude a name or root-relative glob (repeatable)", "排除名称或相对根目录的通配路径，可重复"), func(pattern string) error {
		opts.Ignore = append(opts.Ignore, pattern)
		return nil
	})
	path := flags.String("previous", "", lang.text("read a prior JSON snapshot for this root", "读取该根目录的历史 JSON 快照"))
	db := flags.String("db", "", lang.text("index in a local database outside ROOT and analyze video keyframes", "在根目录之外建立本地索引，并分析视频关键帧"))
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		return errors.New(usage)
	}
	if *db != "" {
		if *path != "" {
			return errors.New(lang.text("-db loads its own previous scan, omit -previous", "-db 自动读取历史扫描，请去掉 -previous"))
		}
		snapshot, err := catalog.Scan(ctx, *db, flags.Arg(0), opts)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(snapshot)
	}
	var previous *asset.Snapshot
	if *path != "" {
		var err error
		previous, err = loadSnapshot(*path)
		if err != nil {
			return fmt.Errorf(lang.text("read previous snapshot: %w", "读取历史快照失败：%w"), err)
		}
	}
	snapshot, err := asset.Scan(ctx, flags.Arg(0), previous, opts)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(snapshot)
}

func loadSnapshot(path string) (*asset.Snapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	var previous asset.Snapshot
	if err := decoder.Decode(&previous); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("unexpected data after snapshot")
	}
	return &previous, nil
}
