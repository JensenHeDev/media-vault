package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"media-vault/catalog"
	"media-vault/dedupe"
)

func query(ctx context.Context, args []string, stdout, stderr io.Writer, lang cliLanguage) error {
	usage := lang.help()
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprintln(stderr, usage); flags.PrintDefaults() }
	db := flags.String("db", "", lang.text("existing media-vault SQLite file", "已有的 Media Vault SQLite 索引"))
	var filter catalog.Filter
	var threshold, rating int
	var tags []string
	var clearTags bool
	switch command {
	case "search":
		flags.IntVar(&filter.Limit, "limit", 25, lang.text("page size from 1 to 500", "每页 1 至 500 项"))
		flags.IntVar(&filter.Offset, "offset", 0, lang.text("skip this many results", "跳过指定数量的结果"))
		flags.StringVar(&filter.Model, "model", "", lang.text("match the exact model name", "精确匹配模型名称"))
		flags.StringVar(&filter.Tag, "tag", "", lang.text("match the exact tag", "精确匹配标签"))
		flags.IntVar(&filter.MinRating, "min-rating", 0, lang.text("minimum rating from 0 to 5", "最低评分，0 至 5"))
	case "dedupe":
		flags.IntVar(&threshold, "threshold", 6, lang.text("inclusive pHash Hamming distance from 0 to 64", "pHash 汉明距离上限，0 至 64，含边界"))
	case "inspect":
		flags.Func("tag", lang.text("replace tags with this list (repeatable)", "用此列表替换标签，可重复"), func(value string) error { tags = append(tags, value); return nil })
		flags.BoolVar(&clearTags, "clear-tags", false, lang.text("remove all tags in the index", "清空该素材的索引标签"))
		flags.IntVar(&rating, "rating", 0, lang.text("set 1 to 5 stars in the index, or 0 to clear", "设置 1 至 5 星，0 清空评分"))
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *db == "" || (command == "dedupe" && flags.NArg() != 0) || (command == "inspect" && (flags.NArg() != 1 || flags.Arg(0) == "")) {
		return errors.New(usage)
	}
	if clearTags {
		if tags != nil {
			return errors.New(lang.text("-clear-tags conflicts with -tag", "-clear-tags 与 -tag 不能同时使用"))
		}
		tags = []string{}
	}
	var stars *int
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "rating" {
			stars = &rating
		}
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	edit := tags != nil || stars != nil
	store, err := catalog.Open(*db, edit)
	if err != nil {
		return err
	}
	defer store.Close()
	var result any
	switch command {
	case "search":
		filter.Query = strings.Join(flags.Args(), " ")
		result, err = store.Search(ctx, filter)
	case "dedupe":
		if threshold < 0 || threshold > 64 {
			return errors.New(lang.text("threshold must be 0..64", "阈值必须为 0 至 64"))
		}
		items, e := store.Fingerprints(ctx)
		if e != nil {
			return e
		}
		result, err = dedupe.Group(items, threshold)
	case "inspect":
		path := filepath.ToSlash(flags.Arg(0))
		if edit {
			result, err = store.Annotate(ctx, path, tags, stars)
		} else {
			result, err = store.Inspect(path)
		}
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(result)
}
