package pipeline

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"balun/internal/config"
	"balun/internal/ffmpeg"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSubtitleNamesSayTheirLanguageAndFlags(t *testing.T) {
	for name, want := range map[string]string{
		".en":              "eng",
		".eng.forced":      "eng forced",
		".English.SDH":     "eng sdh",
		".fr":              "fre",
		".fra":             "fre",
		".pt-BR":           "por",
		"2_French":         "fre",
		"3_English.forced": "eng forced",
		".nothing.to.say":  "und",
		".German.hi":       "ger sdh",
		"English (Forced)": "eng forced",
		".zh.cc":           "chi sdh",
	} {
		l, forced, sdh := parseSubName(name)
		got := l
		if forced {
			got += " forced"
		}
		if sdh {
			got += " sdh"
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
}

func TestFindExternalSubs(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "Movie.2024.1080p.mkv")
	write(t, video, "v")
	write(t, filepath.Join(dir, "Movie.2024.1080p.en.srt"), "1")
	write(t, filepath.Join(dir, "Movie.2024.1080p.fr.forced.ass"), "1")
	write(t, filepath.Join(dir, "Movie.2024.1080p.es.sub"), "1")
	write(t, filepath.Join(dir, "Movie.2024.1080p.es.idx"), "1")
	write(t, filepath.Join(dir, "Other.Movie.en.srt"), "1") // another video's
	write(t, filepath.Join(dir, "Movie.2024.1080p.nfo"), "1")
	write(t, filepath.Join(dir, "Subs", "3_German.srt"), "1") // the only video here: it is its
	got := FindExternalSubs(video)
	var names []string
	for _, e := range got {
		names = append(names, filepath.Base(e.Path)+"|"+e.Lang+"|"+map[bool]string{true: "forced", false: ""}[e.Forced])
	}
	want := []string{"3_German.srt|ger|", "Movie.2024.1080p.en.srt|eng|", "Movie.2024.1080p.es.sub|spa|", "Movie.2024.1080p.fr.forced.ass|fre|forced"}
	sort.Strings(names)
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("found %v", names)
	}
	for _, e := range got {
		if e.Ext == "sub" && filepath.Base(e.Companion) != "Movie.2024.1080p.es.idx" {
			t.Errorf(".sub without its .idx: %+v", e)
		}
	}

	// with several videos in a folder, a flat Subs folder cannot be told apart: only a folder named after the video counts
	write(t, filepath.Join(dir, "Movie.2025.mkv"), "v")
	write(t, filepath.Join(dir, "Subs", "Movie.2024.1080p", "2_Italian.srt"), "1")
	got = FindExternalSubs(video)
	names = nil
	for _, e := range got {
		names = append(names, filepath.Base(e.Path))
	}
	if strings.Contains(strings.Join(names, ","), "3_German.srt") || !strings.Contains(strings.Join(names, ","), "2_Italian.srt") {
		t.Fatalf("found %v", names)
	}
}

func TestSidecarNames(t *testing.T) {
	ext := []ExternalSub{
		{Lang: "eng", Ext: "srt"}, {Lang: "eng", Ext: "srt"}, {Lang: "fre", Ext: "ass", Forced: true},
		{Lang: "und", Ext: "srt"}, {Lang: "eng", Ext: "srt", SDH: true},
	}
	got := SidecarNames("Show.S01E01.H.265-GRP", ext)
	want := []string{"Show.S01E01.H.265-GRP.eng.srt", "Show.S01E01.H.265-GRP.eng.2.srt", "Show.S01E01.H.265-GRP.fre.forced.ass", "Show.S01E01.H.265-GRP.srt", "Show.S01E01.H.265-GRP.eng.sdh.srt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("names: %v", got)
	}
}

func extProfile(mode string) config.Profile {
	p := config.DefaultProfile()
	p.Subtitles.External = mode
	return p
}

func TestWhatHappensToExternalSubtitles(t *testing.T) {
	dir := t.TempDir()
	en := filepath.Join(dir, "a.en.srt")
	fr := filepath.Join(dir, "a.fr.srt")
	bad := filepath.Join(dir, "a.eng.forced.srt")
	pic := filepath.Join(dir, "a.eng.sup")
	write(t, en, "1\n00:00:01,000 --> 00:00:02,000\nHi\n")
	write(t, fr, "1\n00:00:01,000 --> 00:00:02,000\nSalut\n")
	if err := os.WriteFile(bad, []byte{0x31, 0x0a, 0xe9, 0xe8}, 0o644); err != nil { // latin-1, not UTF-8
		t.Fatal(err)
	}
	write(t, pic, "PG")
	ext := []ExternalSub{
		{Path: en, Ext: "srt", Lang: "eng"}, {Path: fr, Ext: "srt", Lang: "fre"},
		{Path: bad, Ext: "srt", Lang: "eng", Forced: true}, {Path: pic, Ext: "sup", Lang: "eng"},
	}
	in := info(h264, audio("ac3", "eng", 2, "stereo"))

	// ignore: nothing
	if pl := MakePlanWith(in, extProfile("ignore"), ext); len(pl.ExtSubs) != 0 || len(pl.ExtKeep) != 0 {
		t.Fatalf("ignore: %+v %+v", pl.ExtSubs, pl.ExtKeep)
	}
	// keep: the wanted languages (the default profile keeps eng and und) are copied beside the result
	pl := MakePlanWith(in, extProfile("keep"), ext)
	if len(pl.ExtSubs) != 0 || len(pl.ExtKeep) != 3 {
		t.Fatalf("keep: %+v %+v", pl.ExtSubs, pl.ExtKeep)
	}
	// embed: text ones in UTF-8 are embedded, the rest stay files
	pl = MakePlanWith(in, extProfile("embed"), ext)
	if len(pl.ExtSubs) != 1 || pl.ExtSubs[0].Path != en || pl.ExtSubs[0].Convert != "srt" || len(pl.ExtKeep) != 2 {
		t.Fatalf("embed: %+v %+v", pl.ExtSubs, pl.ExtKeep)
	}
	if !strings.Contains(strings.Join(pl.Notes, "|"), "not UTF-8") {
		t.Fatalf("a latin-1 file is explained: %v", pl.Notes)
	}
	// mp4 holds only mov_text
	p := extProfile("embed")
	p.Video.Container = "mp4"
	if pl := MakePlanWith(in, p, ext); len(pl.ExtSubs) != 1 || pl.ExtSubs[0].Convert != "mov_text" {
		t.Fatalf("mp4: %+v", pl.ExtSubs)
	}
	// embedded already: the same language is not added twice
	withSub := info(h264, audio("ac3", "eng", 2, "stereo"), ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Lang: "eng"})
	if pl := MakePlanWith(withSub, extProfile("embed"), ext[:1]); len(pl.ExtSubs) != 0 {
		t.Fatalf("duplicate: %+v", pl.ExtSubs)
	}

	// the plan and the ffmpeg command carry them: one more input per embedded file, mapped and tagged
	both := extProfile("embed")
	both.Languages.Keep = []string{"eng", "fre"}
	pl = MakePlanWith(in, both, ext[:2])
	args := strings.Join(BuildArgs("/src.mkv", "/dst.mkv", pl, both, Options{Encoder: EncoderSoftware}), " ")
	for _, want := range []string{"-i /src.mkv -i " + en + " -i " + fr, "-map 1:0 -map 2:0", "-c:s:0 srt -metadata:s:s:0 language=eng", "-c:s:1 srt -metadata:s:s:1 language=fre"} {
		if !strings.Contains(args, want) {
			t.Errorf("ffmpeg arguments lack %q:\n%s", want, args)
		}
	}
	text := strings.Join(pl.Describe(), "|")
	if !strings.Contains(text, "external subtitles: embed 2 (eng, fre)") {
		t.Fatalf("describe: %s", text)
	}
}
