// Command devfake runs a fake qBittorrent for trying the GUI without a real one.
// Login: admin / secret. Usage: go run ./cmd/devfake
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
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
}
