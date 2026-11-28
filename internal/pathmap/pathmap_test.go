package pathmap_test

import (
	"testing"

	"holytranscode/internal/pathmap"
)

func TestMap(t *testing.T) {
	rules := []pathmap.Rule{
		{Client: "/data/torrents", App: "/downloads"},
		{Client: "/data/torrents/radarr", App: "/movies-in"}, // more specific rule must win
		{Client: "/data", App: "/other"},
	}
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"/data/torrents/tv/Show/ep1.mkv", "/downloads/tv/Show/ep1.mkv", true},
		{"/data/torrents/radarr/Movie/m.mkv", "/movies-in/Movie/m.mkv", true},
		{"/data/torrents", "/downloads", true},
		{"/data/usenet/x.nzb", "/other/usenet/x.nzb", true},
		{"/data/torrentsX/y", "/other/torrentsX/y", true}, // must not match "/data/torrents" mid-word
		{"/elsewhere/z", "/elsewhere/z", false},
	}
	for _, c := range cases {
		got, ok := pathmap.Map(rules, c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("Map(%q) = %q,%v want %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestMapRootAndWindows(t *testing.T) {
	got, ok := pathmap.Map([]pathmap.Rule{{Client: "/", App: "/mnt/host"}}, "/a/b.mkv")
	if !ok || got != "/mnt/host/a/b.mkv" {
		t.Errorf("root rule: %q %v", got, ok)
	}
	got, ok = pathmap.Map([]pathmap.Rule{{Client: "/data", App: `D:\dl`}}, "/data/x/y.mkv")
	if !ok || got != `D:\dl\x\y.mkv` {
		t.Errorf("windows app path: %q %v", got, ok)
	}
	got, ok = pathmap.Map([]pathmap.Rule{{Client: `D:\dl`, App: "/downloads"}}, `D:\dl\x\y.mkv`)
	if !ok || got != "/downloads/x/y.mkv" {
		t.Errorf("windows client path: %q %v", got, ok)
	}
}

func TestNormalize(t *testing.T) {
	out, err := pathmap.Normalize([]pathmap.Rule{{Client: " /data/ ", App: "/downloads/"}, {}})
	if err != nil || len(out) != 1 || out[0].Client != "/data" || out[0].App != "/downloads" {
		t.Fatalf("normalize: %+v %v", out, err)
	}
	bad := [][]pathmap.Rule{
		{{Client: "/a", App: ""}},
		{{Client: "relative/path", App: "/x"}},
		{{Client: "/a", App: "x"}},
		{{Client: "/a", App: "/x"}, {Client: "/a/", App: "/y"}},
	}
	for i, b := range bad {
		if _, err := pathmap.Normalize(b); err == nil {
			t.Errorf("case %d should be rejected", i)
		}
	}
}
