package web

import "net/http"

// Combined serves the emulated qBittorrent and SABnzbd on the GUI's own port too, so
// HolyArrs can be pointed at one address:
//
//	http://host:port            qBittorrent (its /api/v2 paths are the root's)
//	http://host:port/qbit       qBittorrent
//	http://host:port/sab        SABnzbd
//	http://host:port/sabnzbd    SABnzbd under its usual URL base
//
// None of these paths collide with the GUI's own routes. The dedicated ports keep working.
func Combined(gui, qbit, sab http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/qbit/", http.StripPrefix("/qbit", qbit))
	mux.Handle("/sab/", http.StripPrefix("/sab", sab))
	mux.Handle("/sabnzbd/", sab)
	mux.Handle("/api/v2/", qbit)
	mux.Handle("/", gui)
	return mux
}
