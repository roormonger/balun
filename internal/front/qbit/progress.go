package qbit

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	backend "balun/internal/backend/qbit"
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
func (d *Door) patchTorrents(raw []byte, clientID, stopped string) []byte {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var ts []map[string]any
	if err := dec.Decode(&ts); err != nil {
		return nil
	}
	changed := false
	kept := ts[:0]
	for _, t := range ts {
		hash, _ := t["hash"].(string)
		category, _ := t["category"].(string)
		state, _ := t["state"].(string)
		progress := number(t["progress"])
		d2 := d.rep.Decide("qbit", clientID, hash, category, progress, report.QbitDone(state, progress))
		if d2.Mode == report.Hide {
			changed = true
			continue
		}
		kept = append(kept, t)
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
		case report.Published:
			// Done, and the files are the results: in the output folder, in a folder of their own.
			setProgress(t, 1, size)
			t["state"] = stopped
			t["dlspeed"], t["upspeed"] = 0, 0
			t["eta"] = 8640000
			t["save_path"], t["content_path"] = d2.SaveDir, d2.ContentDir
		}
	}
	if !changed {
		return nil
	}
	out, err := json.Marshal(kept)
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

// stoppedState is the state a finished download that is no longer seeding is reported in:
// qBittorrent 5 calls it stoppedUP, older versions pausedUP.
func (d *Door) stoppedState(ctx context.Context, cl *backend.Client, clientID string) string {
	d.mu.Lock()
	cached, fresh := d.stopped[clientID], time.Since(d.stoppedAt[clientID]) < time.Minute
	d.mu.Unlock()
	if cached != "" && fresh {
		return cached
	}
	state := "stoppedUP"
	if v, err := cl.Version(ctx); err == nil {
		v = strings.TrimLeft(strings.TrimSpace(v), "vV")
		if major, _, _ := strings.Cut(v, "."); major != "" {
			if n, err := strconv.Atoi(major); err == nil && n < 5 {
				state = "pausedUP"
			}
		}
	}
	d.mu.Lock()
	d.stopped[clientID], d.stoppedAt[clientID] = state, time.Now()
	d.mu.Unlock()
	return state
}

// patchFiles answers /torrents/files for a download that was transcoded with the result files:
// names relative to the output folder, which is the path reported for the download.
func (d *Door) patchFiles(hash, clientID string) []byte {
	dec, ok := d.rep.Results("qbit", clientID, hash)
	if !ok {
		return nil
	}
	files := make([]map[string]any, 0, len(dec.Files))
	for i, rel := range dec.Files {
		var size int64
		if st, err := os.Stat(filepath.Join(dec.Root(), filepath.FromSlash(rel))); err == nil {
			size = st.Size()
		}
		files = append(files, map[string]any{"index": i, "name": rel, "size": size, "progress": 1, "priority": 1,
			"is_seed": false, "piece_range": []int{0, 0}, "availability": 1})
	}
	out, err := json.Marshal(files)
	if err != nil {
		return nil
	}
	return out
}

// patchProperties points a transcoded download's save path at the output folder.
func (d *Door) patchProperties(raw []byte, hash, clientID string) []byte {
	dec, ok := d.rep.Results("qbit", clientID, hash)
	if !ok {
		return nil
	}
	m := map[string]any{}
	j := json.NewDecoder(bytes.NewReader(raw))
	j.UseNumber()
	if j.Decode(&m) != nil {
		return nil
	}
	m["save_path"] = dec.SaveDir
	out, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return out
}

// withoutOurs takes the downloads this app made results for out of a delete request: deleting the
// results the connected app imported must not delete the real download. It returns the request
// body to send on, and whether anything is left to send.
func (d *Door) withoutOurs(body []byte, clientID string) ([]byte, bool) {
	form, err := url.ParseQuery(string(body))
	if err != nil || form.Get("hashes") == "" {
		return body, true
	}
	var keep []string
	handled := false
	for _, h := range strings.Split(form.Get("hashes"), "|") {
		switch {
		case h == "":
		case h != "all" && d.rep.Remove("qbit", clientID, h):
			handled = true
		default:
			keep = append(keep, h)
		}
	}
	if !handled {
		return body, true
	}
	if len(keep) == 0 {
		return nil, false
	}
	form.Set("hashes", strings.Join(keep, "|"))
	return []byte(form.Encode()), true
}
