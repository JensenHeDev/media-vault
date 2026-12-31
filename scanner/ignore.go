package scanner

import (
	"fmt"
	"path"
	"strings"
)

type ignoreRule struct {
	parts           []string
	basename        bool
	directoriesOnly bool
}

type ignoreRules []ignoreRule

// ValidateIgnore checks settings before they are persisted.
func ValidateIgnore(patterns []string) error {
	_, err := compileIgnore(patterns)
	return err
}

// Ignored applies the same file and ancestor rules as the inventory walk.
func Ignored(name string, patterns []string) bool {
	rules, err := compileIgnore(patterns)
	if err != nil || rules.match(name, false) {
		return true
	}
	for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if rules.match(dir, true) {
			return true
		}
	}
	return false
}

func compileIgnore(patterns []string) (ignoreRules, error) {
	rules := make(ignoreRules, 0, len(patterns))
	for _, pattern := range patterns {
		p := strings.TrimSuffix(pattern, "/")
		rule := ignoreRule{
			parts:           strings.Split(strings.TrimPrefix(p, "/"), "/"),
			basename:        !strings.Contains(p, "/"),
			directoriesOnly: strings.HasSuffix(pattern, "/"),
		}
		for _, part := range rule.parts {
			if part == "" || part == "." || part == ".." {
				return nil, fmt.Errorf("scanner: invalid ignore pattern %q", pattern)
			}
			if _, err := path.Match(part, ""); err != nil {
				return nil, fmt.Errorf("scanner: invalid ignore pattern %q: %w", pattern, err)
			}
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

func (rules ignoreRules) match(name string, dir bool) bool {
	var parts []string
	for _, rule := range rules {
		if rule.directoriesOnly && !dir {
			continue
		}
		if rule.basename {
			if ok, _ := path.Match(rule.parts[0], path.Base(name)); ok {
				return true
			}
			continue
		}
		if parts == nil {
			parts = strings.Split(name, "/")
		}
		if matchPath(rule.parts, parts) {
			return true
		}
	}
	return false
}

// Try each ** as an empty match first. On mismatch, let the latest ** consume
// one more component. This avoids recursive branching for patterns with many **.
func matchPath(pattern, names []string) bool {
	p, n, star, retry := 0, 0, -1, 0
	for n < len(names) {
		if p < len(pattern) {
			if pattern[p] == "**" {
				star, retry = p, n
				p++
				continue
			}
			if ok, _ := path.Match(pattern[p], names[n]); ok {
				p++
				n++
				continue
			}
		}
		if star < 0 {
			return false
		}
		retry++
		p, n = star+1, retry
	}
	for p < len(pattern) && pattern[p] == "**" {
		p++
	}
	return p == len(pattern)
}
