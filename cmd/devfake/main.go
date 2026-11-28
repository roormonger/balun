// Command devfake runs a fake qBittorrent and SABnzbd for trying the GUI without real ones.
// qBittorrent login: admin / secret. SABnzbd API key: real-sab-key. Usage: go run ./cmd/devfake
package main

import (
	"fmt"
	"os"
	"os/signal"

	"holytranscode/internal/testutil"
)

func main() {
	f := testutil.NewFakeQbit()
	defer f.Close()
	fmt.Printf("fake qBittorrent at %s (user admin, password secret)\n", f.URL)
	sab := testutil.NewFakeSab()
	defer sab.Close()
	fmt.Printf("fake SABnzbd at %s (API key %s)\n", sab.URL, testutil.SabKey)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
}
