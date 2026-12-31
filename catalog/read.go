package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode"

	"media-vault/asset"
	"media-vault/internal/sqlite"
	"media-vault/metadata"
	"media-vault/scanner"
)

type Record struct {
	asset.Asset
	Tags   []string `json:"tags"`
	Rating int      `json:"rating"`
}

type Filter struct {
	MinSize, MaxSize, FromNS, BeforeNS *int64
	MinDurationMS, BeforeDurationMS    *int64
	Query, Tag, Model, Directory       string
	Sort                               string
	Kind                               asset.Kind
	MinRating, Limit, Offset           int
}

var ErrNotFound = errors.New("asset not found")

const fileFields = `a.id,a.path,a.size,a.mtime_ns,a.sha256`
const fields = fileFields + `,a.kind,a.phash`
const analysisColumns = `,a.width,a.height,a.dhash,a.duration_ms,a.fps,a.thumbnail,a.warnings`
const analysisFields = fields + analysisColumns
const details = analysisFields + `,
 p.asset_id,p.positive,p.negative,p.model,p.sampler,p.seed,
 coalesce(r.stars,0),(SELECT group_concat(tag,char(31)) FROM (SELECT tag FROM tags t WHERE t.asset_id=a.id ORDER BY tag))`
const joins = ` FROM assets a LEFT JOIN prompts p ON p.asset_id=a.id LEFT JOIN ratings r ON r.asset_id=a.id`
const full = `SELECT ` + details + `,w.workflow,w.prompt_graph` + joins + ` LEFT JOIN workflows w ON w.asset_id=a.id`

func fileEntry(r sqlite.Row) scanner.Entry {
	return scanner.Entry{Path: r.Text(1), Size: r.Int64(2), MTimeNS: r.Int64(3), SHA256: r.Text(4)}
}

func fingerprint(r sqlite.Row) asset.Asset {
	return asset.Asset{Entry: fileEntry(r), Kind: asset.Kind(r.Text(5)), PHash: r.Text(6)}
}

func decodeAnalysis(r sqlite.Row, v *asset.Asset) error {
	v.Width, v.Height, v.DHash = int(r.Int64(7)), int(r.Int64(8)), r.Text(9)
	v.DurationMS, v.Thumbnail = r.Int64(10), r.Text(12)
	var err error
	v.FPS, err = strconv.ParseFloat(r.Text(11), 64)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(r.Text(13)), &v.Warnings)
}

func decode(r sqlite.Row, includeGraphs bool) (Record, error) {
	v := Record{Asset: fingerprint(r), Tags: []string{}, Rating: int(r.Int64(20))}
	if err := decodeAnalysis(r, &v.Asset); err != nil {
		return v, err
	}
	if r.Int64(14) != 0 {
		m := &metadata.Metadata{Prompt: r.Text(15), NegativePrompt: r.Text(16), Model: r.Text(17), Sampler: r.Text(18)}
		if raw := r.Text(19); raw != "" {
			seed, err := strconv.ParseUint(raw, 10, 64)
			if err != nil {
				return v, err
			}
			m.Seed = &seed
		}
		if includeGraphs {
			if raw := r.Text(22); raw != "" {
				m.Workflow = json.RawMessage(raw)
			}
			if raw := r.Text(23); raw != "" {
				m.PromptGraph = json.RawMessage(raw)
			}
		}
		v.Metadata = m
	}
	if tags := r.Text(21); tags != "" {
		v.Tags = strings.Split(tags, "\x1f")
	}
	return v, nil
}

func (s *Store) inspect(path string) (int64, Record, error) {
	var id int64
	var v Record
	err := s.db.Query(inventoryQuery(full)+" WHERE a.path=?", func(r sqlite.Row) error {
		var err error
		id = r.Int64(0)
		v, err = decode(r, true)
		return err
	}, path)
	if err == nil && id == 0 {
		err = ErrNotFound
	}
	return id, v, err
}

func (s *Store) Inspect(path string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, v, err := s.inspect(path)
	return v, err
}

// ReviewMetadata adds visual information only to members of a report.
// Avoid pulling workflow blobs or generation prompts into the comparison.
func (s *Store) ReviewMetadata(ctx context.Context, visit func(Record)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Query("SELECT "+tileFields+
		", (SELECT group_concat(tag,char(31)) FROM (SELECT tag FROM tags WHERE asset_id=a.id ORDER BY tag))"+
		tileTables+" WHERE"+notShadowed, func(r sqlite.Row) error {
		var v Record
		v.Path = r.Text(0)
		v.SHA256 = r.Text(2)
		v.Width, v.Height = int(r.Int64(4)), int(r.Int64(5))
		v.DurationMS, v.Rating = r.Int64(6), int(r.Int64(7))
		v.Thumbnail = r.Text(9)
		if tags := r.Text(10); tags != "" {
			v.Tags = strings.Split(tags, "\x1f")
		}
		visit(v)
		return ctx.Err()
	})
}

// Fingerprints skips all graph and prompt data for duplicate reports.
func (s *Store) Fingerprints(ctx context.Context) ([]asset.Asset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var items []asset.Asset
	err := s.db.Query("SELECT "+fields+" FROM inventory a WHERE a.sha256<>'' ORDER BY path", func(r sqlite.Row) error {
		items = append(items, fingerprint(r))
		return ctx.Err()
	})
	return items, err
}

// unicode61 treats an uninterrupted run of Han characters as one token. Add
// word boundaries on both write and search, then match each query word as a
// phrase so adjacent characters retain their order.
func tokenize(s string) string {
	if strings.IndexFunc(s, func(c rune) bool { return unicode.Is(unicode.Han, c) }) < 0 {
		return s
	}
	var b strings.Builder
	for _, c := range s {
		if unicode.Is(unicode.Han, c) {
			b.WriteByte(' ')
			b.WriteRune(c)
			b.WriteByte(' ')
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func match(q string) (string, error) {
	if len(q) > 4096 || strings.IndexByte(q, 0) >= 0 {
		return "", errors.New("invalid or oversized query")
	}
	terms := strings.Fields(q)
	if len(terms) > 64 {
		return "", errors.New("too many search terms")
	}
	for i, t := range terms {
		terms[i] = "\"" + strings.ReplaceAll(tokenize(t), "\"", "\"\"") + "\""
	}
	return strings.Join(terms, " AND "), nil
}

// Keep the two indexed input streams separate until the page is chosen.
// Joining ratings to the inventory view first makes SQLite materialize and
// sort the entire mixed library even for a 48-tile page.
const tileFields = "a.path,a.size,a.sha256,a.kind,a.width,a.height,a.duration_ms,coalesce(r.stars,0),a.mtime_ns,a.thumbnail"
const pendingFields = "a.path,a.size,'',a.kind,0,0,0,0,a.mtime_ns,''"
const tileTables = " FROM assets a LEFT JOIN ratings r ON r.asset_id=a.id"
const notShadowed = " NOT EXISTS (SELECT 1 FROM pending x WHERE x.original=a.id)"
const basenameSQL = "substr(path,length(rtrim(path,replace(path,'/','')))+1) COLLATE NOCASE"

func mixedPage(sort string, text bool) string {
	if text {
		return `WITH hits AS MATERIALIZED (
			SELECT rowid AS id,rank FROM asset_fts WHERE asset_fts MATCH ?
			AND NOT EXISTS (SELECT 1 FROM pending x WHERE x.original=asset_fts.rowid)
			ORDER BY rank,rowid LIMIT ? OFFSET ?)
			SELECT ` + tileFields + `,hits.rank,hits.id FROM hits JOIN assets a ON a.id=hits.id
			LEFT JOIN ratings r ON r.asset_id=a.id
			UNION ALL SELECT ` + pendingFields + `,hits.rank,hits.id
			FROM hits JOIN pending a ON a.id=-hits.id ORDER BY 11,12`
	}
	key, order := "", "1"
	switch sort {
	case "size":
		order = "2 DESC,1"
	case "mtime":
		order = "9 DESC,1"
	case "name":
		key = "," + basenameSQL
		order = "11,1"
	}
	return "SELECT " + tileFields + key + tileTables + " WHERE" + notShadowed +
		" UNION ALL SELECT " + pendingFields + key + " FROM pending a ORDER BY " + order + " LIMIT ? OFFSET ?"
}

// Search returns a page without raw workflow/graph JSON. A blank query browses
// by relative path. Non-empty input is literal text, never raw FTS syntax.
func (s *Store) Search(ctx context.Context, f Filter) ([]Record, error) {
	return s.search(ctx, f, false, nil)
}

func (s *Store) search(ctx context.Context, f Filter, tiles bool, skip *int) ([]Record, error) {
	if f.Limit < 1 || f.Limit > 500 || f.Offset < 0 || f.MinRating < 0 || f.MinRating > 5 {
		return nil, errors.New("limit must be 1..500, offset non-negative, rating 0..5")
	}
	q, err := match(f.Query)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var results []Record
	err = s.transaction(ctx, false, func() error {
		pending, err := s.hasPending()
		if err != nil {
			return err
		}
		results, err = s.searchRows(ctx, f, q, tiles, skip, pending)
		return err
	})
	return results, err
}

func (s *Store) searchRows(ctx context.Context, f Filter, q string, tiles bool, skip *int, pending bool) ([]Record, error) {
	columns, tables := "SELECT "+details, joins
	if tiles {
		columns = "SELECT " + tileFields
		tables = tileTables
		if f.Model != "" {
			tables += " JOIN prompts p ON p.asset_id=a.id"
		}
	}
	if pending {
		tables = inventoryQuery(tables)
	}
	from := tables
	order := "a.path"
	var where []string
	var args []any
	if q != "" {
		from += " JOIN asset_fts ON asset_fts.rowid=a.id"
		where = append(where, "asset_fts MATCH ?")
		args = append(args, q)
		order = "asset_fts.rank,a.id"
	}
	switch f.Sort {
	case "":
	case "size":
		order = "a.size DESC,a.path"
	case "mtime":
		order = "a.mtime_ns DESC,a.path"
	case "duration_asc":
		order = "(a.duration_ms=0),a.duration_ms,a.path"
	case "duration_desc":
		order = "a.duration_ms DESC,a.path"
	case "name":
		// Trim every character except '/' from the right to locate
		// the final component, including for legacy indexes.
		order = strings.ReplaceAll(basenameSQL, "path", "a.path") + ",a.path"
	default:
		return nil, errors.New("invalid sort")
	}
	// Binary range for the literal prefix "directory/". '/' and '0' are
	// consecutive bytes. Even '%' and '_' in a folder name are literal.
	if f.Directory != "" {
		where = append(where, "a.path>=? AND a.path<?")
		args = append(args, f.Directory+"/", f.Directory+"0")
	}
	for _, bound := range []struct {
		sql   string
		value *int64
	}{
		{"a.size>=?", f.MinSize}, {"a.size<=?", f.MaxSize}, {"a.mtime_ns>=?", f.FromNS}, {"a.mtime_ns<?", f.BeforeNS},
		{"a.duration_ms>=?", f.MinDurationMS}, {"a.duration_ms<?", f.BeforeDurationMS},
	} {
		if bound.value != nil {
			where = append(where, bound.sql)
			args = append(args, *bound.value)
		}
	}
	if f.Kind != "" {
		where = append(where, "a.kind=?")
		args = append(args, string(f.Kind))
	}
	if f.MinDurationMS != nil || f.BeforeDurationMS != nil {
		// Duration is meaningful only for completed video analysis. Excluding
		// pending rows prevents an unknown duration from looking like a tiny clip.
		where = append(where, "a.kind='video' AND a.sha256<>'' AND a.duration_ms>0")
	}
	if f.Model != "" {
		where = append(where, "p.model=?")
		args = append(args, f.Model)
	}
	if f.Tag != "" {
		where = append(where, "a.id IN (SELECT asset_id FROM tags WHERE tag=?)")
		args = append(args, f.Tag)
	}
	if f.MinRating > 0 {
		where = append(where, "r.stars>=?")
		args = append(args, int64(f.MinRating))
	}
	if len(where) > 0 {
		from += " WHERE " + strings.Join(where, " AND ")
	}
	sql := columns + from + " ORDER BY " + order + " LIMIT ? OFFSET ?"
	// On broad queries rank only FTS rowids before looking up page details.
	// With other filters the joins must precede pagination.
	ranked := q != "" && len(where) == 1 && f.Sort == ""
	// Inventory projects pending durations as zero. Use that projection for
	// both duration orders so unknowns sort last even during enrichment.
	if pending && tiles && (len(where) == 0 || ranked) && f.Sort != "duration_asc" && f.Sort != "duration_desc" {
		sql = mixedPage(f.Sort, ranked)
	} else if ranked {
		sql = columns + tables + ` JOIN (
   SELECT rowid,rank FROM asset_fts WHERE asset_fts MATCH ?
   AND rowid NOT IN (SELECT original FROM pending WHERE original IS NOT NULL)
   ORDER BY rank,rowid LIMIT ? OFFSET ?
  ) hits ON hits.rowid=a.id ORDER BY hits.rank,a.id`
	}
	args = append(args, int64(f.Limit), int64(f.Offset))
	results := []Record{}
	err := s.db.Query(sql, func(r sqlite.Row) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tiles {
			v := Record{Asset: asset.Asset{Entry: scanner.Entry{Path: r.Text(0), Size: r.Int64(1), SHA256: r.Text(2), MTimeNS: r.Int64(8)}, Thumbnail: r.Text(9), Kind: asset.Kind(r.Text(3)), Width: int(r.Int64(4)), Height: int(r.Int64(5)), DurationMS: r.Int64(6)}, Rating: int(r.Int64(7))}
			results = append(results, v)
			return nil
		}
		v, err := decode(r, false)
		if err != nil {
			return err
		}
		results = append(results, v)
		return nil
	}, args...)
	// A page spanning multiple catalogs can skip an entire directory. Count
	// only if OFFSET advanced beyond its last match, under the same lock.
	if err == nil && skip != nil && f.Offset > 0 {
		*skip = 0
		if len(results) == 0 {
			err = s.db.Query("SELECT count(*)"+from, func(r sqlite.Row) error {
				*skip = max(0, f.Offset-int(r.Int64(0)))
				return ctx.Err()
			}, args[:len(args)-2]...)
		}
	}
	return results, err
}
