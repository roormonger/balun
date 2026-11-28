package main

import "testing"

func TestParseIDs(t *testing.T) {
	for _, c := range []struct {
		puid, pgid     string
		uid, gid       int
		set, wantError bool
	}{
		{"", "", 0, 0, false, false},
		{"1000", "1000", 1000, 1000, true, false},
		{"1000", "100", 1000, 100, true, false},
		{" 568 ", " 568 ", 568, 568, true, false},
		{"1000", "", 1000, 1000, true, false}, // one given: the other follows it
		{"", "100", 100, 100, true, false},
		{"0", "0", 0, 0, true, false}, // root: no change, but valid
		{"abc", "1000", 0, 0, false, true},
		{"1000", "-1", 0, 0, false, true},
		{"1.5", "", 0, 0, false, true},
		{"99999999999", "", 0, 0, false, true},
	} {
		uid, gid, set, err := parseIDs(c.puid, c.pgid)
		if (err != nil) != c.wantError || set != c.set || (err == nil && (uid != c.uid || gid != c.gid)) {
			t.Errorf("parseIDs(%q, %q) = %d, %d, %v, %v", c.puid, c.pgid, uid, gid, set, err)
		}
	}
}

func TestParseUmask(t *testing.T) {
	for in, want := range map[string]int{"022": 0o22, "002": 0o2, "0": 0, " 077 ": 0o77, "0777": 0o777} {
		if got, set, err := parseUmask(in); err != nil || !set || got != want {
			t.Errorf("parseUmask(%q) = %o, %v, %v", in, got, set, err)
		}
	}
	if _, set, err := parseUmask(""); err != nil || set {
		t.Error("empty must leave the umask alone")
	}
	for _, bad := range []string{"89", "abc", "-1", "1000", "2.2"} {
		if _, _, err := parseUmask(bad); err == nil {
			t.Errorf("parseUmask(%q) accepted", bad)
		}
	}
}
