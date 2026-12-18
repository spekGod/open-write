// Package journal records every applied batch so it can be rolled back or undone.
package journal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/ops"
)

// MaxStoredFile is the largest previous file whose content is stored, in bytes (spec section 12).
const MaxStoredFile = config.DefaultMaxStoredFile

// FileRecord describes one touched path. Hashes are full sha256 hex. Before names the
// stored copy of the previous content (relative to the entry directory), or is empty.
type FileRecord struct {
	Path        string   `json:"path"`
	Op          string   `json:"op"`
	Existed     bool     `json:"existed"`
	PrevMode    uint32   `json:"prev_mode"`
	PrevHash    string   `json:"prev_hash,omitempty"`
	NewHash     string   `json:"new_hash,omitempty"`
	Before      string   `json:"before,omitempty"`
	CreatedDirs []string `json:"created_dirs,omitempty"`
}

// Kind says what an entry recorded: an apply, or the undo (or redo) of an earlier entry.
type Kind string

const (
	KindApply Kind = "apply"
	KindUndo  Kind = "undo"
)

// State is where an entry is in its life (spec section 12).
type State string

const (
	StatePending        State = "pending"
	StateApplied        State = "applied"
	StateReverted       State = "reverted"
	StateRolledBack     State = "rolled_back"
	StateRollbackFailed State = "rollback_failed"
)

// AtNew reports whether a file that exists (or not) with content hash h is what the batch left
// here: absent when the batch removed the path, otherwise holding the batch's new content.
func (f FileRecord) AtNew(exists bool, h string) bool {
	return (f.NewHash == "" && !exists) || (exists && h == f.NewHash)
}

// Restorable reports whether the file's previous content can be put back: it did not exist, or
// a copy was stored.
func (f FileRecord) Restorable() bool { return !f.Existed || f.Before != "" }

// RemoveCreatedDirs removes the directories the entry's batch created for files it created,
// if they are empty.
func (m Meta) RemoveCreatedDirs(root string) {
	for _, f := range m.Files {
		if !f.Existed {
			removeCreatedDirs(root, f.CreatedDirs)
		}
	}
}

// Meta is the content of an entry's meta.json (spec section 12).
type Meta struct {
	ID         string       `json:"id"`
	Kind       Kind         `json:"kind"`
	State      State        `json:"state"`
	Created    string       `json:"created"`
	Ops        int          `json:"ops"`
	Files      []FileRecord `json:"files"`
	Seq        int          `json:"seq"`
	Reverts    string       `json:"reverts,omitempty"`
	RevertedBy string       `json:"reverted_by,omitempty"`
}

// Entry is an open journal entry.
type Entry struct {
	root string
	dir  string
	meta Meta
}

// NewID returns a journal id: the UTC time as YYYYMMDDTHHMMSS, a dash and 4 random hex characters.
func NewID(now time.Time) string {
	var suffix [2]byte
	rand.Read(suffix[:])
	return now.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(suffix[:])
}

// Origin says what an entry records: an apply, or the undo of the entry Reverts.
type Origin struct {
	Kind    Kind
	Reverts string
}

// Begin writes a pending entry of the given origin (an apply, or an undo with the id it
// reverts) for changes under root/.open-write/journal/<id>/. The entry gets the next seq, one
// higher than any in the journal; callers hold the workspace lock. Directories are 0700 and
// files 0600.
func Begin(root, id string, changes []ops.Change, nOps int, origin Origin, maxStored int64) (entry *Entry, err error) {
	e := &Entry{root: root, dir: filepath.Join(root, ".open-write", "journal", id)}
	for _, d := range []string{filepath.Join(root, ".open-write"), filepath.Join(root, ".open-write", "journal")} {
		if info, lerr := os.Lstat(d); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("journal path is a symlink: " + d)
		}
	}
	defer func() {
		if err != nil {
			os.RemoveAll(e.dir) // a failed Begin leaves no entry behind
		}
	}()
	existing, err := List(root)
	if err != nil {
		return nil, err
	}
	seq := 1
	if len(existing) > 0 {
		seq = existing[0].Seq + 1
	}
	e.meta = Meta{ID: id, Kind: origin.Kind, State: StatePending, Created: time.Now().UTC().Format(time.RFC3339), Ops: nOps, Seq: seq, Reverts: origin.Reverts}
	if err := os.MkdirAll(filepath.Join(e.dir, "before"), 0o700); err != nil {
		return nil, err
	}
	for i, c := range changes {
		rec := FileRecord{Path: c.Path.Rel, Op: netOp(c), Existed: c.Before.Exists, PrevMode: uint32(c.Before.Mode)}
		if c.Before.Exists {
			rec.PrevHash = hash.Full(c.Before.Data)
			if int64(len(c.Before.Data)) <= maxStored {
				rec.Before = "before/" + strconv.Itoa(i)
				if err := fsx.WriteAtomic(filepath.Join(e.dir, rec.Before), c.Before.Data, 0o600); err != nil {
					return nil, err
				}
			}
		}
		if c.After.Exists {
			rec.NewHash = hash.Full(c.After.Data)
		}
		e.meta.Files = append(e.meta.Files, rec)
	}
	if err := e.writeMeta(); err != nil {
		return nil, err
	}
	if err := EnsureGitignore(root); err != nil {
		return nil, err
	}
	return e, nil
}

// EnsureGitignore adds ".open-write/" to root/.gitignore when root is a git repository
// (a .git directory or file exists) and no such entry is present. The file's mode is kept;
// a new file is 0644.
func EnsureGitignore(root string) error {
	if _, err := os.Lstat(filepath.Join(root, ".git")); err != nil {
		return nil
	}
	path := filepath.Join(root, ".gitignore")
	mode := os.FileMode(0o644)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm()
	case !os.IsNotExist(err):
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line == ".open-write/" || line == ".open-write" {
			return nil
		}
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	return fsx.WriteAtomic(path, append(data, ".open-write/\n"...), mode)
}

// SetCreatedDirs records the directories (absolute, as fsx.MkdirParents returns them) that
// the batch created for file i, stored root-relative, and persists the entry immediately.
func (e *Entry) SetCreatedDirs(i int, dirs []string) error {
	rel := make([]string, 0, len(dirs))
	for _, d := range dirs {
		r, err := filepath.Rel(e.root, d)
		if err != nil {
			return err
		}
		rel = append(rel, filepath.ToSlash(r))
	}
	e.meta.Files[i].CreatedDirs = rel
	return e.writeMeta()
}

// SetState sets the entry's state and persists it.
func (e *Entry) SetState(state State) error {
	e.meta.State = state
	return e.writeMeta()
}

// Meta returns a copy of the entry's metadata.
func (e *Entry) Meta() Meta { return e.meta }

func (e *Entry) writeMeta() error { return writeMeta(e.dir, e.meta) }

func writeMeta(dir string, m Meta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteAtomic(filepath.Join(dir, "meta.json"), data, 0o600)
}

// netOp names the net effect of a change on its path.
func netOp(c ops.Change) string {
	switch {
	case !c.Before.Exists && c.After.Exists:
		return "create"
	case c.Before.Exists && c.After.Exists:
		return "overwrite"
	case c.Before.Exists:
		return "remove"
	}
	return "none"
}
