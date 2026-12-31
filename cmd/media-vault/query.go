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

func query(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprintln(stderr, usage); flags.PrintDefaults() }
	db := flags.String("db", "", "existing media-vault SQLite file")
	var filter catalog.Filter
	var threshold, rating int
	var tags []string
	var clearTags bool
	switch command {
	case "search":
		flags.IntVar(&filter.Limit, "limit", 25, "page size from 1 to 500")
		flags.IntVar(&filter.Offset, "offset", 0, "skip this many results")
		flags.StringVar(&filter.Model, "model", "", "match the exact model name")
		flags.StringVar(&filter.Tag, "tag", "", "match the exact tag")
		flags.IntVar(&filter.MinRating, "min-rating", 0, "minimum rating from 0 to 5")
	case "dedupe":
		flags.IntVar(&threshold, "threshold", 6, "inclusive pHash Hamming distance from 0 to 64")
	case "inspect":
		flags.Func("tag", "replace tags with this list (repeatable)", func(value string) error { tags = append(tags, value); return nil })
		flags.BoolVar(&clearTags, "clear-tags", false, "remove all tags in the index")
		flags.IntVar(&rating, "rating", 0, "set 1 to 5 stars in the index, or 0 to clear")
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
			return errors.New("-clear-tags conflicts with -tag")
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
			return errors.New("threshold must be 0..64")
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
