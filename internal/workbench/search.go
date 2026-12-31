package workbench

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"media-vault/catalog"
)

var sizeFilter = regexp.MustCompile(`(?i)^size:(>=|<=|>|<|=)?([0-9]+(?:\.[0-9]+)?)([kmgt]?b)?$`)

// Parse only the desktop's explicit field operators. Ordinary terms continue
// through the existing literal FTS tokenizer. Date means a local calendar day.
func basicFilters(f *catalog.Filter) bool {
	var words []string
	for _, word := range strings.Fields(f.Query) {
		switch {
		case strings.HasPrefix(word, "date:"):
			d, err := time.ParseInLocation(time.DateOnly, strings.TrimPrefix(word, "date:"), time.Local)
			if err != nil || d.Year() < 1678 || d.Year() > 2261 {
				return false
			}
			start, end := d.UnixNano(), d.AddDate(0, 0, 1).UnixNano()
			f.FromNS, f.BeforeNS = &start, &end
		case strings.HasPrefix(word, "size:"):
			m := sizeFilter.FindStringSubmatch(word)
			if m == nil {
				return false
			}
			n, err := strconv.ParseFloat(m[2], 64)
			if err != nil {
				return false
			}
			unit := map[string]float64{"": 1, "B": 1, "KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30, "TB": 1 << 40}
			n *= unit[strings.ToUpper(m[3])]
			if n >= math.MaxInt64 {
				return false
			}
			value := int64(n)
			switch m[1] {
			case ">":
				value++
				f.MinSize = &value
			case ">=":
				value = int64(math.Ceil(n))
				f.MinSize = &value
			case "<":
				value = int64(math.Ceil(n)) - 1
				f.MaxSize = &value
			case "<=":
				f.MaxSize = &value
			default:
				f.MinSize, f.MaxSize = &value, &value
			}
		default:
			words = append(words, word)
		}
	}
	f.Query = strings.Join(words, " ")
	return true
}
