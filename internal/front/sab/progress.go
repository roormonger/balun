package sab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	backend "balun/internal/backend/sab"
	"balun/internal/report"
)

func num(v any) float64 {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

func decode(raw []byte) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	return m, dec.Decode(&m) == nil
}

// heldSlot is a queue entry shown for a download that is being transcoded, kept so it can be shown
// again when the real listing is missing for a moment.
type heldSlot struct {
	slot map[string]any
	seen time.Time
}

const (
	// afterTranscode is how long a download stays in the queue after its transcode ends. The app reads the
	// queue and the history in two requests; a download that moves from one to the other between them
	// must not be missing from both, or the app takes it as removed and forgets it.
	afterTranscode = 20 * time.Second
	// listingOutage is how long a transcoding download is kept in the queue while SABnzbd cannot be listed.
	listingOutage = 10 * time.Minute
)

// patchQueue rewrites the progress of the downloads in SABnzbd's queue, and adds the finished
// downloads whose transcode is not done yet, as downloads that are almost there. It returns the
// new body, or nil to send the real one as it is.
func (d *Door) patchQueue(ctx context.Context, cl *backend.Client, raw []byte, clientID string) []byte {
	m, ok := decode(raw)
	if !ok {
		return nil
	}
	q, _ := m["queue"].(map[string]any)
	slots, _ := q["slots"].([]any)
	if q == nil {
		return nil
	}
	changed := false
	kept := make([]any, 0, len(slots))
	for _, s := range slots {
		slot, _ := s.(map[string]any)
		id, _ := slot["nzo_id"].(string)
		cat, _ := slot["cat"].(string)
		dec := d.rep.Decide("sab", clientID, id, cat, num(slot["percentage"])/100, false)
		if dec.Mode == report.Hide {
			changed = true
			continue
		}
		kept = append(kept, s)
		if dec.Mode != report.Downloading {
			continue
		}
		changed = true
		mb := num(slot["mb"])
		slot["percentage"] = strconv.Itoa(int(math.Round(dec.Progress * 100)))
		slot["mbleft"] = fmt.Sprintf("%.2f", mb*(1-dec.Progress))
	}
	if gone := len(slots) - len(kept); gone > 0 {
		slots = kept
		q["slots"] = slots
		for _, k := range []string{"noofslots", "noofslots_total"} {
			if _, has := q[k]; has {
				q[k] = int64(num(q[k])) - int64(gone)
			}
		}
	}

	// Finished downloads that are still being transcoded stay in the queue.
	added := 0
	seen := map[string]bool{}
	listed := true
	now := time.Now()
	inQueue := map[string]bool{}
	for _, s := range slots {
		if slot, _ := s.(map[string]any); slot != nil {
			if id, _ := slot["nzo_id"].(string); id != "" {
				inQueue[id] = true
			}
		}
	}
	for _, p := range d.cfg.ActiveProfiles() {
		cat := p.SabCategory
		if cat == "" || seen[cat] {
			continue
		}
		seen[cat] = true
		jobs, err := cl.JobsInCategory(ctx, cat)
		if err != nil {
			listed = false
			continue
		}
		for _, j := range jobs {
			if !j.Done || j.Storage == "" {
				continue
			}
			dec := d.rep.Decide("sab", clientID, j.ID, cat, 1, true)
			if dec.Mode != report.Processing {
				continue
			}
			mb := float64(j.Size) / (1 << 20)
			slot := map[string]any{
				"nzo_id": j.ID, "filename": j.Name, "cat": cat, "status": "Downloading", "priority": "Normal",
				"percentage": strconv.Itoa(int(math.Round(dec.Progress * 100))),
				"mb":         fmt.Sprintf("%.2f", mb), "mbleft": fmt.Sprintf("%.2f", mb*(1-dec.Progress)),
				"timeleft": "0:00:00", "index": len(slots),
			}
			slots = append(slots, slot)
			inQueue[j.ID] = true
			d.hold(clientID, j.ID, slot, now)
			added++
		}
	}
	// A download shown a moment ago that is not listed now: keep showing it while it is still being
	// transcoded and SABnzbd could not be listed, or just after its transcode ended.
	for _, id := range d.heldIDs(clientID) {
		if inQueue[id] {
			continue
		}
		slot, ok := d.keep(clientID, id, now, listed, func(cat string) report.Mode {
			return d.rep.Decide("sab", clientID, id, cat, 1, true).Mode
		})
		if !ok {
			continue
		}
		slot["index"] = len(slots)
		slots = append(slots, slot)
		added++
	}
	if added > 0 {
		changed = true
		q["slots"] = slots
		for _, k := range []string{"noofslots", "noofslots_total"} {
			if _, has := q[k]; has {
				q[k] = int64(num(q[k])) + int64(added)
			}
		}
	}
	if !changed {
		return nil
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return out
}

// patchHistory takes the downloads whose transcode is not done yet out of SABnzbd's history (they
// are shown in the queue instead), and marks the ones whose transcode failed as failed when the
// engine is set to hold those.
func (d *Door) patchHistory(raw []byte, clientID string) []byte {
	m, ok := decode(raw)
	if !ok {
		return nil
	}
	h, _ := m["history"].(map[string]any)
	slots, _ := h["slots"].([]any)
	if h == nil {
		return nil
	}
	changed := false
	kept := make([]any, 0, len(slots))
	for _, s := range slots {
		slot, _ := s.(map[string]any)
		status, _ := slot["status"].(string)
		if !strings.EqualFold(status, "Completed") {
			kept = append(kept, s)
			continue
		}
		id, _ := slot["nzo_id"].(string)
		cat, _ := slot["category"].(string)
		switch d.rep.Decide("sab", clientID, id, cat, 1, true).Mode {
		case report.Processing:
			changed = true
			continue
		case report.Hide:
			changed = true
			continue
		case report.Failed:
			changed = true
			slot["status"] = "Failed"
			slot["fail_message"] = "The transcode failed. See the job's log in Balun."
		case report.Published:
			// Done: the files are the results, in the output folder.
			changed = true
			dec := d.rep.Decide("sab", clientID, id, cat, 1, true)
			slot["storage"] = dec.ContentDir
			if _, has := slot["path"]; has {
				slot["path"] = dec.ContentDir
			}
		}
		kept = append(kept, s)
	}
	if !changed {
		return nil
	}
	if gone := len(slots) - len(kept); gone > 0 {
		h["slots"] = kept
		if _, has := h["noofslots"]; has {
			h["noofslots"] = int64(num(h["noofslots"])) - int64(gone)
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return out
}

// withoutOurs takes the downloads this app made results for out of a delete request: deleting the
// results the connected app imported must not delete the real download. It returns the query to
// send on, and whether anything is left to send.
//
// When a history delete is only for downloads this app made results for, it also asks SABnzbd to
// delete their files. The connected app clears a finished job without its files, but the imported
// copy is the result in the output folder, so the original files in the download folder would
// stay forever. (A usenet download has nothing to seed.)
func (d *Door) withoutOurs(q url.Values, clientID string) (url.Values, bool) {
	mode := q.Get("mode")
	if (mode != "history" && mode != "queue") || q.Get("name") != "delete" || q.Get("value") == "" {
		return q, true
	}
	var keep []string
	handled := false
	allOurs := true
	for _, id := range strings.Split(q.Get("value"), ",") {
		if id == "" {
			continue
		}
		if id == "all" || !d.rep.HasResults("sab", clientID, id) {
			allOurs = false
		}
		if id != "all" && d.rep.Remove("sab", clientID, id) {
			handled = true
		} else {
			keep = append(keep, id)
		}
	}
	if len(keep) == 0 {
		return q, !handled
	}
	out := url.Values{}
	for k, v := range q {
		out[k] = append([]string(nil), v...)
	}
	if mode == "history" && allOurs && q.Get("del_files") != "1" {
		out.Set("del_files", "1")
	}
	out.Set("value", strings.Join(keep, ","))
	return out, true
}

func (d *Door) heldKey(clientID, id string) string { return clientID + "|" + id }

func (d *Door) hold(clientID, id string, slot map[string]any, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.held == nil {
		d.held = map[string]heldSlot{}
	}
	d.held[d.heldKey(clientID, id)] = heldSlot{slot: slot, seen: now}
}

// heldIDs lists the downloads of a client that were shown in the queue.
func (d *Door) heldIDs(clientID string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var ids []string
	prefix := clientID + "|"
	for k := range d.held {
		if strings.HasPrefix(k, prefix) {
			ids = append(ids, strings.TrimPrefix(k, prefix))
		}
	}
	return ids
}

// keep says whether a remembered queue entry is still shown, and forgets it when it is not.
// A download the app has removed (hidden) is never kept.
func (d *Door) keep(clientID, id string, now time.Time, listed bool, modeOf func(cat string) report.Mode) (map[string]any, bool) {
	d.mu.Lock()
	h, ok := d.held[d.heldKey(clientID, id)]
	d.mu.Unlock()
	if !ok {
		return nil, false
	}
	age := now.Sub(h.seen)
	cat, _ := h.slot["cat"].(string)
	mode := modeOf(cat)
	show := mode != report.Hide && mode != report.Failed
	if listed {
		show = show && age < afterTranscode
	} else {
		show = show && age < listingOutage && mode == report.Processing
	}
	if !show {
		d.mu.Lock()
		delete(d.held, d.heldKey(clientID, id))
		d.mu.Unlock()
		return nil, false
	}
	out := make(map[string]any, len(h.slot))
	for k, v := range h.slot {
		out[k] = v
	}
	return out, true
}
