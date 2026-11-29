package main

import (
	"fmt"
	"strconv"
	"strings"
)

// parseIDs reads PUID and PGID. When only one is given the other takes the same number (a
// user and a group with the same id is the usual layout). Neither set means "do not change
// user". 0 is allowed and means root.
func parseIDs(puid, pgid string) (uid, gid int, set bool, err error) {
	puid, pgid = strings.TrimSpace(puid), strings.TrimSpace(pgid)
	if puid == "" && pgid == "" {
		return 0, 0, false, nil
	}
	parse := func(name, v string) (int, error) {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1<<30 {
			return 0, fmt.Errorf("%s must be a whole number (a user or group id), not %q", name, v)
		}
		return n, nil
	}
	switch {
	case puid != "" && pgid != "":
		if uid, err = parse("PUID", puid); err != nil {
			return
		}
		gid, err = parse("PGID", pgid)
	case puid != "":
		if uid, err = parse("PUID", puid); err == nil {
			gid = uid
		}
	default:
		if gid, err = parse("PGID", pgid); err == nil {
			uid = gid
		}
	}
	return uid, gid, err == nil, err
}

// parseUmask reads UMASK as an octal number such as 022 or 002. Empty means "leave it".
func parseUmask(v string) (mask int, set bool, err error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false, nil
	}
	n, err := strconv.ParseInt(v, 8, 32)
	if err != nil || n < 0 || n > 0o777 {
		return 0, false, fmt.Errorf("UMASK must be an octal number such as 022 or 002, not %q", v)
	}
	return int(n), true, nil
}
