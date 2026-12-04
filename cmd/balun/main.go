// Command balun runs the GUI and the emulated qBittorrent and SABnzbd front doors.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	backend "balun/internal/backend/qbit"
	sabbackend "balun/internal/backend/sab"
	"balun/internal/cleanup"
	"balun/internal/config"
	front "balun/internal/front/qbit"
	sabfront "balun/internal/front/sab"
	"balun/internal/secrets"
	"balun/internal/store"
	"balun/internal/watch"
	"balun/internal/web"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	dataDir := env("DATA_DIR", "./data")
	webAddr := env("WEB_LISTEN", ":8080")
	backendAddr := env("BACKEND_LISTEN", ":8081")

	if err := applyUmask(); err != nil {
		log.Fatalf("%v", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	// With PUID/PGID set (and the container started as root), the app runs as that user from
	// here on, with the data folder handed to it. Nothing else on disk is changed.
	if err := dropPrivileges(dataDir); err != nil {
		log.Fatalf("PUID/PGID: %v", err)
	}
	st, err := store.Open(filepath.Join(dataDir, "balun.db"))
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer st.Close()

	box, err := secrets.Open(dataDir)
	if err != nil {
		log.Fatalf("secret key: %v", err)
	}
	log.Printf("saved credentials are encrypted with the %s", box.Source)
	if box.Created {
		log.Printf("NOTICE: SECRET_KEY is not set, so a random key was generated and saved in %s. To keep the key outside the data "+
			"folder, copy it into a SECRET_KEY environment variable (Settings > Security shows it to a signed-in user).", box.KeyFile)
	}
	cfg, err := config.LoadWithSecrets(st, box)
	if err != nil {
		log.Fatalf("settings: %v", err)
	}
	if msg := cfg.SecretsError(); msg != "" {
		log.Printf("WARNING: %s", msg)
	}
	prov := backend.NewProvider(cfg)
	sabProv := sabbackend.NewProvider(cfg)

	gui, err := web.New(cfg, st, prov, sabProv, backendAddr)
	if err != nil {
		log.Fatalf("gui: %v", err)
	}

	runCtx, stopRun := context.WithCancel(context.Background())
	defer stopRun()
	// Posters and summaries are kept with the logs' age limit (30 days unused when there is none).
	gui.Origins().SetCache(runCtx, filepath.Join(dataDir, "cache"), func() time.Duration {
		if d := cfg.Logs().MaxAgeDays; d > 0 {
			return time.Duration(d) * 24 * time.Hour
		}
		return 30 * 24 * time.Hour
	})
	if err := gui.Start(runCtx); err != nil {
		log.Fatalf("job queue: %v", err)
	}
	defer gui.Close()
	// Finished downloads in a profile's category are queued for processing (when switched on).
	wt := watch.New(cfg, st, gui.Manager(), prov, sabProv)
	wt.Origins = gui.Origins()
	wt.Start(runCtx)
	// Transcoded files that were imported are removed from the output folder (when switched on).
	cleanup.New(cfg, st, gui.Origins()).Start(runCtx)

	qbitDoor := front.New(cfg, prov, st)
	sabDoor := sabfront.New(cfg, sabProv, st)
	// What the doors tell the connected apps about a download includes its transcode.
	qbitDoor.SetReporter(gui.Reporter())
	sabDoor.SetReporter(gui.Reporter())
	// Two ports: the GUI, and the backend port where both emulated clients answer (qBittorrent
	// under /api/v2, SABnzbd at /api), so the connected apps are given http://host:8081 for either.
	servers := []*http.Server{
		{Addr: webAddr, Handler: gui.Handler(), ReadHeaderTimeout: 10 * time.Second},
		{Addr: backendAddr, Handler: web.Backend(qbitDoor, sabDoor), ReadHeaderTimeout: 10 * time.Second},
	}
	errc := make(chan error, len(servers))
	for _, s := range servers {
		go func(s *http.Server) {
			log.Printf("listening on %s", s.Addr)
			errc <- s.ListenAndServe()
		}(s)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case <-stop:
		log.Print("shutting down")
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server error: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(ctx)
	}
}
