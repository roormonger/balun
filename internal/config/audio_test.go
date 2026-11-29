package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLegacyStereoBecomesATrack(t *testing.T) {
	old := `{"name":"Movies","category":"m","paths":{"outputDir":"/out"},"files":{"extensions":["mkv"]},
	"languages":{"keep":["eng"]},"video":{"preset":"p5","qp":22,"container":"mkv","dolbyVision":"skip","hevcSource":"copy"},
	"stereo":{"enabled":true,"bitrateK":256,"title":"English Stereo (AAC)","makeDefault":true,"placeFirst":true,"skipIfEnglishExists":true,"downmix":"plain"},
	"verify":{"fullDecode":"full"}}`
	var p Profile
	if err := json.Unmarshal([]byte(old), &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Audio.Tracks) != 1 || !p.Audio.KeepOthers || p.LegacyStereo != nil {
		t.Fatalf("upgrade: %+v", p.Audio)
	}
	if g := p.Audio.Tracks[0]; g.Layout != "stereo" || g.Codec != "aac" || g.BitrateK != 256 || !g.Default || !g.UseExisting || g.Downmix != "plain" {
		t.Errorf("track: %+v", g)
	}
	out, _ := json.Marshal(p)
	if strings.Contains(string(out), `"stereo":{`) {
		t.Errorf("legacy field still saved: %s", out)
	}
}

func TestAudioTrackRules(t *testing.T) {
	p := DefaultProfile()
	p.Name, p.Category = "t", "t"
	p.Audio.Tracks = []AudioTrack{{Layout: "7.1", Codec: "ac3", Downmix: "plain"}}
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "7.1") {
		t.Errorf("7.1 AC3: %v", err)
	}
	p.Audio.Tracks = []AudioTrack{{Layout: "5.1", Codec: "ac3", BitrateK: 800}}
	if err := p.Validate(); err == nil {
		t.Error("AC3 800k accepted")
	}
	p.Audio.Tracks, p.Audio.KeepOthers = []AudioTrack{}, false
	if err := p.Validate(); err == nil {
		t.Error("no tracks at all accepted")
	}
	p.Audio.Tracks = []AudioTrack{{Layout: "5.1", Codec: "eac3"}, {Layout: "stereo", Codec: "opus"}}
	if err := p.Validate(); err != nil {
		t.Errorf("valid list: %v", err)
	}
}
