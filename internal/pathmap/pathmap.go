// Package pathmap translates paths between the download client's view of the
// filesystem and this app's view (they differ when the containers mount the same
// folder at different places).
package pathmap

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Rule says: what the client calls Client, this app calls App.
type Rule struct {
	Client string `json:"client"`
	App    string `json:"app"`
}

// \x5c is a backslash: the class accepts "/" and "\" after a drive letter ("C:\" or "C:/").
var absRe = regexp.MustCompile(`^(/|[A-Za-z]:[/\x5c])`)

// IsAbs reports whether p looks like an absolute Linux or Windows path.
func IsAbs(p string) bool { return absRe.MatchString(p) }

func trimSep(p string) string {
	t := strings.TrimRight(p, `/\`)
	if t == "" && p != "" { // the root itself ("/")
		return p[:1]
	}
	return t
}

func slash(p string) string { return strings.ReplaceAll(p, `\`, "/") }

// Normalize trims the rules, checks them and returns the cleaned list.
func Normalize(in []Rule) ([]Rule, error) {
	out := make([]Rule, 0, len(in))
	seen := map[string]bool{}
	for i, r := range in {
		r.Client = trimSep(strings.TrimSpace(r.Client))
		r.App = trimSep(strings.TrimSpace(r.App))
		if r.Client == "" && r.App == "" { // an empty row the user left in the form
			continue
		}
		n := i + 1
		switch {
		case r.Client == "" || r.App == "":
			return nil, fmt.Errorf("mapping %d: fill in both folders, or remove the row", n)
		case !IsAbs(r.Client):
			return nil, fmt.Errorf("mapping %d: “%s” is not an absolute folder path (it should start with /)", n, r.Client)
		case !IsAbs(r.App):
			return nil, fmt.Errorf("mapping %d: “%s” is not an absolute folder path (it should start with /)", n, r.App)
		}
		key := slash(r.Client)
		if seen[key] {
			return nil, errors.New("two mappings start from the same client folder “" + r.Client + "”")
		}
		seen[key] = true
		out = append(out, r)
	}
	return out, nil
}

// Map translates a client path to this app's path using the longest matching rule.
// It reports false when no rule applies (the path is returned unchanged then).
func Map(rules []Rule, p string) (string, bool) {
	sp := slash(p)
	best, bestLen := -1, -1
	for i, r := range rules {
		c := slash(r.Client)
		cc := strings.TrimRight(c, "/") // "/" becomes "" and matches every absolute path
		if sp == cc || strings.HasPrefix(sp, cc+"/") {
			if len(cc) > bestLen {
				best, bestLen = i, len(cc)
			}
		}
	}
	if best < 0 {
		return p, false
	}
	rest := sp[bestLen:] // "" or begins with "/"
	app := rules[best].App
	if strings.Contains(app, `\`) && !strings.Contains(app, "/") { // a Windows-style folder
		rest = strings.ReplaceAll(rest, "/", `\`)
	}
	if rest == "" {
		return app, true
	}
	return strings.TrimRight(app, `/\`) + rest, true
}
