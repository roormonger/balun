//go:build linux

package main

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"syscall"
)

// applyUmask sets the file creation mask from UMASK (022 by default makes files 644, 002
// makes them group-writable), for the app and the ffmpeg it starts.
func applyUmask() error {
	mask, set, err := parseUmask(os.Getenv("UMASK"))
	if err != nil || !set {
		return err
	}
	syscall.Umask(mask)
	return nil
}

// chownTree gives root and everything under it to uid:gid. Links are not followed.
func chownTree(root string, uid, gid int) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, uid, gid)
	})
}

// dropPrivileges runs the rest of the program as PUID:PGID when the container was started as
// root and those variables are set (like the linuxserver.io images). The data folder is
// handed to that user first, because earlier runs as root left its files owned by root.
// Media, download and output folders are never changed: only the user the app runs as.
//
// With rootless Docker or Podman, the container's root already is the host user, so leave
// PUID and PGID unset (or 0): setting them to the host user's id would run the app as a
// different, mapped user.
func dropPrivileges(dataDir string) error {
	uid, gid, set, err := parseIDs(os.Getenv("PUID"), os.Getenv("PGID"))
	if err != nil || !set {
		return err
	}
	if os.Geteuid() != 0 {
		log.Printf("PUID/PGID are ignored: the container was not started as root (it runs as user %d:%d)", os.Geteuid(), os.Getegid())
		return nil
	}
	if uid == 0 && gid == 0 {
		log.Print("running as root (PUID and PGID are 0)")
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := chownTree(dataDir, uid, gid); err != nil {
		return fmt.Errorf("cannot give the data folder %s to user %d:%d: %w", dataDir, uid, gid, err)
	}
	if err := syscall.Setgroups([]int{gid}); err != nil {
		return fmt.Errorf("cannot set the group list: %w", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("cannot switch to group %d: %w", gid, err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("cannot switch to user %d: %w", uid, err)
	}
	log.Printf("running as user %d:%d (PUID/PGID); the data folder %s now belongs to it", uid, gid, dataDir)
	return nil
}
