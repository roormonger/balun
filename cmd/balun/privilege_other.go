//go:build !linux

package main

import (
	"log"
	"os"
)

// PUID, PGID and UMASK only apply to the Linux container; elsewhere they are ignored.
func applyUmask() error { return nil }

func dropPrivileges(string) error {
	if os.Getenv("PUID") != "" || os.Getenv("PGID") != "" {
		log.Print("PUID/PGID are ignored on this operating system")
	}
	return nil
}
