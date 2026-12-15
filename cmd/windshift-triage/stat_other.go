//go:build !unix

package main

import "os"

// statOwnerUIDGID reports ok=false where POSIX ownership does not exist;
// callers skip the readable-checkout verification, which is unix-only.
func statOwnerUIDGID(_ os.FileInfo) (int, int, bool) {
	return 0, 0, false
}
