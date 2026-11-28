// Command devfake runs a fake qBittorrent, SABnzbd and HolyArrs API for trying the GUI without real ones.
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
	ha := testutil.NewFakeHolyArrs("")
	defer ha.Close()
	fmt.Printf("fake HolyArrs at %s (API key %s)\n", ha.URL, testutil.HolyArrsKey)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
}
