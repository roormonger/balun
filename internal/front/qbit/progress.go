package qbit

import (
	"bytes"
	"encoding/json"

	"balun/internal/report"
)

// processingSpeed is the download speed shown for a download that is being transcoded, so it does
// not look stalled to the connected app.
const processingSpeed = 64 << 10

// number reads a JSON number (as decoded with UseNumber) as a float.
func number(v any) float64 {
	n, ok := v.(json.Number)
	if !ok {
		return 0
	}
	f, _ := n.Float64()
	return f
}

// patchTorrents rewrites the progress of the torrents in /torrents/info: the real download fills
// the first part of the bar, and a finished download whose transcode is not done yet is still
// "downloading". It returns the new body, or nil to send the real one as it is.
func (d *Door) patchTorrents(raw []byte, clientID string) []byte {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var ts []map[string]any
	if err := dec.Decode(&ts); err != nil {
		return nil
	}
	changed := false
	for _, t := range ts {
		hash, _ := t["hash"].(string)
		category, _ := t["category"].(string)
		state, _ := t["state"].(string)
		progress := number(t["progress"])
		d2 := d.rep.Decide("qbit", clientID, hash, category, progress, report.QbitDone(state, progress))
		if d2.Mode == report.Pass {
			continue
		}
		changed = true
		size := number(t["size"])
		switch d2.Mode {
		case report.Downloading:
			setProgress(t, d2.Progress, size)
		case report.Processing:
			setProgress(t, d2.Progress, size)
			t["state"] = "downloading"
			t["dlspeed"] = processingSpeed
			t["upspeed"] = 0
			t["eta"] = 8640000 // qBittorrent's "unknown"
			t["completion_on"] = -1
		case report.Failed:
			t["state"] = "error"
		}
	}
	if !changed {
		return nil
	}
	out, err := json.Marshal(ts)
	if err != nil {
		return nil
	}
	return out
}

func setProgress(t map[string]any, p, size float64) {
	t["progress"] = p
	t["amount_left"] = int64(size * (1 - p))
	t["completed"] = int64(size * p)
}
