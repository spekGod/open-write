package cli

import (
	"errors"
	"io"

	"github.com/spekGod/open-write/internal/journal"
	"github.com/spekGod/open-write/internal/result"
)

// runJournal implements `open-write journal [ID] [--full] [--root P]`. It only reads: it never
// takes the lock and never heals a pending entry.
func runJournal(args []string, stdout io.Writer, getwd func() (string, error)) int {
	fs := newFlagSet("journal")
	rootFlag := fs.String("root", "", "")
	full := fs.Bool("full", false, "")
	ids, err := parseIntermixed(fs, args)
	if err != nil {
		return fail(stdout, result.InvalidField, err.Error())
	}
	if len(ids) > 1 {
		return fail(stdout, result.InvalidField, "journal takes at most one entry id")
	}
	jail, jerr := openJail(*rootFlag, "", getwd)
	if jerr != nil {
		return failWith(stdout, "", []result.Error{*jerr}, "")
	}
	root := jail.Root

	if len(ids) == 1 {
		m, err := journal.Load(root, ids[0])
		if errors.Is(err, journal.ErrNotFound) {
			return failWith(stdout, root, []result.Error{{Code: result.JournalNotFound, Msg: "no journal entry " + ids[0]}}, "")
		}
		if err != nil {
			return failWith(stdout, root, []result.Error{result.JournalErr(err)}, "")
		}
		d := result.JournalDetail{ID: m.ID, Kind: string(m.Kind), State: string(m.State), Created: m.Created, Ops: m.Ops,
			Reverts: m.Reverts, RevertedBy: m.RevertedBy, Files: []result.JournalFile{}}
		for _, f := range m.Files {
			d.Files = append(d.Files, result.JournalFile{Path: f.Path, Op: f.Op,
				PrevHash: abbrevHash(f.PrevHash, *full), NewHash: abbrevHash(f.NewHash, *full),
				Restorable: f.Restorable()})
		}
		result.Write(stdout, result.JournalShow{OK: true, Root: root, Entry: d})
		return 0
	}

	all, err := journal.List(root)
	if err != nil {
		return failWith(stdout, root, []result.Error{result.JournalErr(err)}, "")
	}
	entries := []result.JournalSummary{}
	for _, m := range all {
		entries = append(entries, result.JournalSummary{ID: m.ID, Kind: string(m.Kind), State: string(m.State), Created: m.Created,
			Ops: m.Ops, Files: len(m.Files), Reverts: m.Reverts, RevertedBy: m.RevertedBy})
	}
	result.Write(stdout, struct {
		OK      bool                    `json:"ok"`
		Root    string                  `json:"root"`
		Entries []result.JournalSummary `json:"entries"`
	}{true, root, entries})
	return 0
}

// abbrevHash cuts a full hash to the 12 characters the other commands print, unless full is set.
func abbrevHash(h string, full bool) string {
	if full || len(h) <= 12 {
		return h
	}
	return h[:12]
}
