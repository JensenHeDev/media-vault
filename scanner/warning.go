package scanner

import (
	"errors"
	"io/fs"
	"strings"
)

// Warning describes a skipped source without including a native error string,
// which may expose the absolute root or other local paths.
type Warning struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Reason    string `json:"reason"`
}

const (
	PermissionDenied = "permission_denied"
	FileBusy         = "file_busy"
)

// AccessWarning only downgrades access errors below the root. Cancellation,
// source replacement, I/O corruption and storage failures remain fatal.
func AccessWarning(name string, dir bool, err error) (Warning, bool) {
	if name == "." || !fs.ValidPath(name) {
		return Warning{}, false
	}
	w := Warning{Path: name, Directory: dir}
	switch {
	case errors.Is(err, fs.ErrPermission):
		w.Reason = PermissionDenied
	case fileBusy(err):
		w.Reason = FileBusy
	default:
		return Warning{}, false
	}
	return w, true
}

// A denied subtree is unknown, not deleted. Check exact path components so
// closing "album" never keeps stale entries in "album-2".
func (r *Result) classifyMissing(remaining map[string]struct{}, rules ignoreRules) {
	var blocked map[string]bool
	if len(r.Warnings) != 0 && len(remaining) != 0 {
		blocked = make(map[string]bool, len(r.Warnings))
		for _, w := range r.Warnings {
			blocked[w.Path] = w.Directory
		}
	}
	for name := range remaining {
		if blocked != nil && !rules.match(name, false) {
			_, keep := blocked[name]
			for p := name; !keep; {
				i := strings.LastIndexByte(p, '/')
				if i < 0 {
					break
				}
				p = p[:i]
				if rules.match(p, true) {
					break
				}
				keep = blocked[p]
			}
			if keep {
				r.Retained = append(r.Retained, name)
				continue
			}
		}
		r.Removed = append(r.Removed, name)
	}
}
