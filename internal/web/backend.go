package web

import (
	"net/http"
	"strings"
)

// Backend serves both emulated clients on one port, the backend port, so the connected apps are pointed at
// http://host:port for qBittorrent and for SABnzbd alike. The two never collide: qBittorrent lives
// under /api/v2/ and SABnzbd answers /api (and /sabnzbd/api), and the SABnzbd door refuses
// anything that is not one of its own API paths. A download client in particular is reached by
// putting its id in front: /<id>/api/v2/... and /<id>/api. Without one, the first enabled client
// answers.
func Backend(qbit, sab http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v2/") || strings.Contains(r.URL.Path, "/api/v2/") {
			qbit.ServeHTTP(w, r)
			return
		}
		sab.ServeHTTP(w, r)
	})
}
