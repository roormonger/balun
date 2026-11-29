package web

import (
	"context"
	"sort"
	"strings"
)

// categoryList is what the saved download clients of one kind say their categories are.
type categoryList struct {
	Names      []string
	Configured int      // how many clients of this kind are saved and enabled
	Connected  int      // how many of them answered
	Errors     []string // for those that did not
}

// merge adds one client's answer, or its failure.
func (l *categoryList) merge(label string, cats []string, err error) {
	if err != nil {
		l.Errors = append(l.Errors, "Could not read the categories from "+label+": "+err.Error())
		return
	}
	l.Connected++
	have := map[string]bool{}
	for _, n := range l.Names {
		have[n] = true
	}
	for _, n := range cats {
		if !have[n] {
			l.Names = append(l.Names, n)
		}
	}
	sort.Strings(l.Names)
}

func (l categoryList) has(name string) bool {
	for _, n := range l.Names {
		if n == name {
			return true
		}
	}
	return false
}

// qbitCategories asks every enabled qBittorrent for its categories and merges them.
func (s *Server) qbitCategories(c context.Context) categoryList {
	l := categoryList{Names: []string{}}
	for _, nc := range s.prov.All() {
		l.Configured++
		cats, err := nc.Client.Categories(c)
		l.merge(nc.Name, cats, err)
	}
	return l
}

// sabCategories asks every enabled SABnzbd for its categories and merges them.
func (s *Server) sabCategories(c context.Context) categoryList {
	l := categoryList{Names: []string{}}
	for _, nc := range s.sabProv.All() {
		l.Configured++
		cats, err := nc.Client.Categories(c)
		l.merge(nc.Name, cats, err)
	}
	return l
}

// problem is the message to show when no client of the kind answered ("" when one did).
func (l categoryList) problem(none string) string {
	switch {
	case l.Configured == 0:
		return none
	case l.Connected == 0:
		return strings.Join(l.Errors, " ")
	}
	return ""
}
