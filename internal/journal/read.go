package journal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spekGod/open-write/internal/config"
)

// ErrNotFound means no journal entry has the requested id.
var ErrNotFound = errors.New("journal entry not found")

func journalDir(root string) string { return filepath.Join(root, ".open-write", "journal") }

// List returns every entry's metadata, newest first by seq. An entry without a seq (written
// before milestone 3) sorts after all that have one, newest id first. A directory without a
// meta.json is skipped.
func List(root string) ([]Meta, error) {
	dirs, err := os.ReadDir(journalDir(root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Meta
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		m, err := Load(root, d.Name())
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seq != out[j].Seq {
			return out[i].Seq > out[j].Seq
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Load reads one entry's metadata. A missing entry, or an id that is not a plain directory
// name, is ErrNotFound.
func Load(root, id string) (Meta, error) {
	if strings.ContainsAny(id, `/\`) {
		return Meta{}, ErrNotFound
	}
	data, err := os.ReadFile(filepath.Join(journalDir(root), id, "meta.json"))
	if os.IsNotExist(err) {
		return Meta{}, ErrNotFound
	}
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return Meta{}, err
	}
	return m, nil
}

// StoredBefore returns the stored previous content of f. ok is false when none is stored:
// the file did not exist before the batch (check f.Existed), or it was over MaxStoredFile.
func StoredBefore(root string, m Meta, f FileRecord) (data []byte, ok bool, err error) {
	if f.Before == "" {
		return nil, false, nil
	}
	data, err = os.ReadFile(filepath.Join(journalDir(root), m.ID, filepath.FromSlash(f.Before)))
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// MarkReverted records that entry reverted was reverted by entry revertedBy, and flips the chain
// beneath it (spec section 12): if reverted is itself an undo entry, what it reverted is applied
// again, and if that is an undo entry too, what it reverted is reverted again, and so on. A
// target that has been pruned ends the walk.
func MarkReverted(root, reverted, revertedBy string) error {
	cur, err := setState(root, reverted, StateReverted, revertedBy)
	if err != nil {
		return err
	}
	reapply := true
	for cur.Kind == KindUndo && cur.Reverts != "" {
		state, by := StateReverted, cur.ID
		if reapply {
			state, by = StateApplied, ""
		}
		t, err := setState(root, cur.Reverts, state, by)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		cur, reapply = t, !reapply
	}
	return nil
}

// Retention is how many journal entries are kept (spec section 12).
const Retention = config.DefaultKeep

// sweepMetaless deletes journal directories that have no meta.json: a crash inside Begin leaves
// one, and List skips it, so nothing else would ever remove it.
func sweepMetaless(root string) error {
	dirs, err := os.ReadDir(journalDir(root))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		if _, err := Load(root, d.Name()); errors.Is(err, ErrNotFound) {
			if err := os.RemoveAll(filepath.Join(journalDir(root), d.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// Prune deletes the entries older than the newest keep, by seq. An entry still pending is never
// deleted: it holds what recovery needs. The caller holds the workspace lock.
func Prune(root string, keep int) error {
	if err := sweepMetaless(root); err != nil {
		return err
	}
	all, err := List(root)
	if err != nil {
		return err
	}
	if len(all) <= keep {
		return nil
	}
	for _, m := range all[keep:] {
		if m.State == StatePending {
			continue
		}
		if err := os.RemoveAll(filepath.Join(journalDir(root), m.ID)); err != nil {
			return err
		}
	}
	return nil
}
