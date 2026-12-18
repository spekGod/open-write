// Package lock serialises the commands that write to a workspace (spec section 10).
package lock

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/spekGod/open-write/internal/result"
)

// Timeout is how long Acquire waits for another writer before giving up.
var Timeout = 10 * time.Second

const pollEvery = 50 * time.Millisecond

// Acquire takes the exclusive lock at root/.open-write/lock, creating .open-write (0700) if needed.
// It polls until Timeout, then fails with code Locked. release gives the lock up and is safe to call twice.
func Acquire(root string) (release func(), err *result.Error) {
	dir := filepath.Join(root, ".open-write")
	if info, lerr := os.Lstat(dir); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, &result.Error{Code: result.JournalError, Msg: "journal path is a symlink: " + dir}
	}
	if merr := os.MkdirAll(dir, 0o700); merr != nil {
		return nil, &result.Error{Code: result.JournalError, Msg: merr.Error()}
	}
	f, oerr := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if oerr != nil {
		return nil, &result.Error{Code: result.JournalError, Msg: oerr.Error()}
	}
	deadline := time.Now().Add(Timeout)
	for {
		ferr := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if ferr == nil {
			break
		}
		if ferr != syscall.EWOULDBLOCK || time.Now().After(deadline) {
			f.Close()
			if ferr == syscall.EWOULDBLOCK {
				return nil, &result.Error{Code: result.Locked, Msg: "another open-write is writing to this workspace"}
			}
			return nil, &result.Error{Code: result.IOError, Msg: ferr.Error()}
		}
		time.Sleep(pollEvery)
	}
	var once sync.Once
	return func() { once.Do(func() { f.Close() }) }, nil // closing the file drops the flock
}
