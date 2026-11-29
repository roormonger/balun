package config

// Video codecs an encoder can write.
const (
	CodecHEVC = "hevc"
	CodecH264 = "h264"
	CodecAV1  = "av1"
)

// Rate-control modes. What the quality number means depends on the mode and the encoder:
// qp is NVENC's constant quantiser, cq its constant-quality VBR, crf the software
// encoders' constant rate factor. All of them: lower is better and bigger.
const (
	RateQP      = "qp"
	RateCQ      = "cq"
	RateCRF     = "crf"
	RateBitrate = "bitrate"
)

// Encoder describes one ffmpeg video encoder a profile can use, and which settings it has.
type Encoder struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Codec    string   `json:"codec"`
	Hardware bool     `json:"hardware"` // runs on the NVIDIA GPU
	Modes    []string `json:"modes"`
	// DefaultMode, DefaultQuality and DefaultPreset are what a new profile (or a switch to
	// this encoder) starts with.
	DefaultMode    string   `json:"defaultMode"`
	DefaultQuality int      `json:"defaultQuality"`
	MaxQuality     int      `json:"maxQuality"`
	Presets        []string `json:"presets"`
	DefaultPreset  string   `json:"defaultPreset"`
	Tunes          []string `json:"tunes"` // beyond "none"
	// TenBit says the encoder can write 10-bit pictures (HDR, or SDR with less banding).
	TenBit bool `json:"tenBit"`
}

var x26xPresets = []string{"ultrafast", "superfast", "veryfast", "faster", "fast", "medium", "slow", "slower", "veryslow"}

// Encoders lists every encoder a profile can pick. NVENC ones need an NVIDIA card; the
// others run on any CPU (Intel or AMD alike).
var Encoders = []Encoder{
	{ID: "hevc_nvenc", Label: "HEVC (H.265), NVIDIA GPU", Codec: CodecHEVC, Hardware: true, Modes: []string{RateQP, RateCQ, RateBitrate},
		DefaultMode: RateQP, DefaultQuality: 22, MaxQuality: 51, Presets: []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7"}, DefaultPreset: "p5", TenBit: true},
	{ID: "h264_nvenc", Label: "H.264, NVIDIA GPU", Codec: CodecH264, Hardware: true, Modes: []string{RateQP, RateCQ, RateBitrate},
		DefaultMode: RateQP, DefaultQuality: 21, MaxQuality: 51, Presets: []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7"}, DefaultPreset: "p5"},
	{ID: "av1_nvenc", Label: "AV1, NVIDIA GPU (RTX 40 series and newer)", Codec: CodecAV1, Hardware: true, Modes: []string{RateCQ, RateBitrate},
		DefaultMode: RateCQ, DefaultQuality: 28, MaxQuality: 51, Presets: []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7"}, DefaultPreset: "p5", TenBit: true},
	{ID: "libx265", Label: "HEVC (H.265), CPU (x265)", Codec: CodecHEVC, Modes: []string{RateCRF, RateBitrate},
		DefaultMode: RateCRF, DefaultQuality: 24, MaxQuality: 51, Presets: x26xPresets, DefaultPreset: "medium",
		Tunes: []string{"grain", "animation", "fastdecode"}, TenBit: true},
	{ID: "libx264", Label: "H.264, CPU (x264)", Codec: CodecH264, Modes: []string{RateCRF, RateBitrate},
		DefaultMode: RateCRF, DefaultQuality: 21, MaxQuality: 51, Presets: x26xPresets, DefaultPreset: "medium",
		Tunes: []string{"film", "animation", "grain", "fastdecode"}},
	{ID: "libsvtav1", Label: "AV1, CPU (SVT-AV1)", Codec: CodecAV1, Modes: []string{RateCRF, RateBitrate},
		DefaultMode: RateCRF, DefaultQuality: 30, MaxQuality: 63,
		Presets:       []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13"},
		DefaultPreset: "8", TenBit: true},
}

// EncoderByID finds an encoder by its ffmpeg name.
func EncoderByID(id string) (Encoder, bool) {
	for _, e := range Encoders {
		if e.ID == id {
			return e, true
		}
	}
	return Encoder{}, false
}

// HasMode reports whether the encoder offers a rate-control mode.
func (e Encoder) HasMode(m string) bool { return oneOf(m, e.Modes...) }

// DefaultVideoFor returns v with the encoder-specific settings reset to the defaults of
// encoder id: what a switch of encoder in the GUI does.
func DefaultVideoFor(v Video, id string) Video {
	e, ok := EncoderByID(id)
	if !ok {
		return v
	}
	v.Encoder, v.RateControl, v.Quality, v.Preset = e.ID, e.DefaultMode, e.DefaultQuality, e.DefaultPreset
	v.BitrateK, v.Tune, v.AQ = 0, "", false
	return v
}

func init() {
	// The GUI reads Tunes as a list, so an encoder with none must say [] and not null.
	for i := range Encoders {
		if Encoders[i].Tunes == nil {
			Encoders[i].Tunes = []string{}
		}
	}
}
