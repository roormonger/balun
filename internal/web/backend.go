package web

import "net/http"

// Backend serves both emulated clients on one port, the backend port, so the connected apps are pointed at
// http://host:port for qBittorrent and for SABnzbd alike, with no path added. The two never
// collide: qBittorrent lives under /api/v2/ and SABnzbd answers /api (and /sabnzbd/api), and
// the SABnzbd door refuses anything that is not one of its own API paths.
func Backend(qbit, sab http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/v2/", qbit)
	mux.Handle("/", sab)
	return mux
}
