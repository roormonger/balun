// Package frontutil holds the small helpers the emulated front doors share: a status
// recording response writer and secret-free summaries of request bodies for the log.
package frontutil

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// StatusWriter records the status code written to a response.
type StatusWriter struct {
	http.ResponseWriter
	Status int
}

// WriteHeader records and forwards the status code.
func (w *StatusWriter) WriteHeader(code int) {
	w.Status = code
	w.ResponseWriter.WriteHeader(code)
}

// Write records an implicit 200 and forwards the bytes.
func (w *StatusWriter) Write(b []byte) (int, error) {
	if w.Status == 0 {
		w.Status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Summarize returns a short, secret-free description of a request body for the log.
// URLs/magnets are reduced to their length (they can carry tracker passkeys) and
// uploaded files to their name and size.
func Summarize(r *http.Request, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var parts []string
	switch {
	case mt == "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return "unparseable form"
		}
		keys := make([]string, 0, len(form))
		for k := range form {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, k+"="+SafeValue(k, form.Get(k)))
		}
	case strings.HasPrefix(mt, "multipart/") && params["boundary"] != "":
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for i := 0; i < 50; i++ {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(io.LimitReader(p, 1<<20))
			if p.FileName() != "" {
				parts = append(parts, p.FormName()+"=<file "+Truncate(p.FileName(), 60)+", "+strconv.Itoa(len(data))+" bytes>")
			} else {
				parts = append(parts, p.FormName()+"="+SafeValue(p.FormName(), string(data)))
			}
		}
	default:
		return mt + ", " + strconv.Itoa(len(body)) + " bytes"
	}
	return Truncate(strings.Join(parts, " "), 600)
}

// SafeValue shortens a value for the log, hiding the ones that can carry secrets.
func SafeValue(key, v string) string {
	switch strings.ToLower(key) {
	case "password", "ma_password", "ma_username", "apikey", "nzbkey", "urls", "url", "cookie":
		return "<" + strconv.Itoa(len(v)) + " chars>"
	}
	return Truncate(v, 80)
}

// Truncate cuts s to n bytes, marking the cut.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// FormFields returns the plain (non-file) fields of a form-encoded or multipart body.
func FormFields(contentType string, body []byte) url.Values {
	out := url.Values{}
	if len(body) == 0 {
		return out
	}
	mt, params, _ := mime.ParseMediaType(contentType)
	switch {
	case mt == "application/x-www-form-urlencoded":
		if form, err := url.ParseQuery(string(body)); err == nil {
			out = form
		}
	case strings.HasPrefix(mt, "multipart/") && params["boundary"] != "":
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for i := 0; i < 50; i++ {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			if p.FileName() != "" {
				_, _ = io.Copy(io.Discard, p)
				continue
			}
			data, _ := io.ReadAll(io.LimitReader(p, 1<<20))
			out.Add(p.FormName(), string(data))
		}
	}
	return out
}
