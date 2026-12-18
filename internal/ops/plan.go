// Package ops validates a batch against the files on disk and the path policy,
// producing the change set that apply later writes.
package ops

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/config"
	"github.com/spekGod/open-write/internal/diff"
	"github.com/spekGod/open-write/internal/edit"
	"github.com/spekGod/open-write/internal/fsx"
	"github.com/spekGod/open-write/internal/hash"
	"github.com/spekGod/open-write/internal/result"
	"github.com/spekGod/open-write/internal/text"
)

// MaxFile is the largest file open-write will read or edit, in bytes (spec section 6).
const MaxFile = config.DefaultMaxFile

// State is a file's existence, content and mode.
type State struct {
	Exists bool
	Data   []byte
	Mode   os.FileMode
}

// Change is the net change to one path: its state before the batch and after it.
type Change struct {
	Path          fsx.Path
	Before, After State
}

// ChangeSet is the validated outcome of a batch. Files has one entry per op, in op order. Each
// entry's Added and Removed count that op's own change; Changes holds the net change per path.
type ChangeSet struct {
	Changes []Change
	Files   []result.File
}

// Unchanged reports whether the batch leaves every path exactly as it found it: the same
// existence, bytes and mode. Such a batch has nothing to journal or write.
func (cs ChangeSet) Unchanged() bool {
	for _, c := range cs.Changes {
		if c.Before.Exists != c.After.Exists || !bytes.Equal(c.Before.Data, c.After.Data) || (c.After.Exists && c.Before.Mode != c.After.Mode) {
			return false
		}
	}
	return true
}

// Plan validates every op in b against disk and policy without writing anything.
// If any op fails, every failure is returned and the ChangeSet is empty.
func Plan(b batch.Batch, j fsx.Jail) (ChangeSet, []result.Error) {
	p := &planner{jail: j, current: map[string]State{}, slot: map[string]int{}, pending: map[string]*segment{}}
	for _, op := range b.Ops {
		if op.Glob == "" {
			p.plan(op)
			continue
		}
		for _, one := range p.expandGlob(op) {
			p.plan(one)
		}
	}
	for _, ch := range p.cs.Changes {
		p.flush(ch.Path.Rel)
	}
	if len(p.errs) > 0 {
		// Overlaps are found when a path's edits are applied, after later ops were checked.
		sort.SliceStable(p.errs, func(i, j int) bool { return opOf(p.errs[i]) < opOf(p.errs[j]) })
		return ChangeSet{}, p.errs
	}
	return p.cs, nil
}

// planner holds the state of one Plan call.
type planner struct {
	jail    fsx.Jail
	cs      ChangeSet
	errs    []result.Error
	current map[string]State // each path's state at the start of its open segment
	slot    map[string]int   // each path's index in cs.Changes
	pending map[string]*segment
}

// segment is a run of edits to one path between whole-file ops. Every edit addresses base.
type segment struct {
	base  State
	edits []edit.Edit
	files []int // indexes in ChangeSet.Files of the ops that made these edits
	first int   // index of the first op that added an edit
}

func (s *segment) add(op int, edits []edit.Edit, file int) {
	if len(s.edits) == 0 {
		s.first = op
	}
	s.edits = append(s.edits, edits...)
	s.files = append(s.files, file)
}

func (p *planner) fail(op batch.Op, code result.Code, msg string) {
	idx := op.Index
	p.errs = append(p.errs, result.Error{Op: &idx, Path: op.Path, Code: code, Msg: msg})
}

func (p *planner) failStale(op batch.Op, cur State) {
	idx := op.Index
	p.errs = append(p.errs, result.Error{Op: &idx, Path: op.Path, Code: result.StaleFile,
		Msg: "file changed since if_hash was taken", CurrentHash: hash.Short(cur.Data),
		CurrentLines: headLines(cur.Data)})
}

// flush applies a path's pending edits, which all address the segment's starting state.
func (p *planner) flush(rel string) {
	seg := p.pending[rel]
	if seg == nil {
		return
	}
	delete(p.pending, rel)
	out, conflicts := edit.Apply(seg.base.Data, seg.edits)
	for _, c := range conflicts {
		op := c.Op
		p.errs = append(p.errs, result.Error{Op: &op, Path: rel, Code: result.OverlappingOps,
			Msg: fmt.Sprintf("overlaps the edit of op %d", c.With)})
	}
	if conflicts != nil {
		return
	}
	if limit := p.jail.Limits.WithDefaults().MaxFile; int64(len(out)) > limit {
		first := seg.first
		p.errs = append(p.errs, result.Error{Op: &first, Path: rel, Code: result.TooLarge,
			Msg: fmt.Sprintf("the edited file would be larger than the %d-byte limit", limit)})
		return
	}
	next := State{Exists: true, Data: out, Mode: seg.base.Mode}
	p.current[rel] = next
	p.cs.Changes[p.slot[rel]].After = next
	h := hash.Short(out)
	for _, i := range seg.files {
		p.cs.Files[i].Hash = &h
	}
}

// plan validates one op and records its effect.
func (p *planner) plan(op batch.Op) {
	idx := op.Index
	path, e := p.jail.Resolve(op.Path)
	if e != nil {
		e.Op = &idx
		p.errs = append(p.errs, *e)
		return
	}
	if _, seen := p.current[path.Rel]; !seen {
		st, code, msg := load(path.Abs, p.jail.Limits.WithDefaults().MaxFile)
		if code != "" {
			p.fail(op, code, msg)
			return
		}
		p.current[path.Rel] = st
		p.slot[path.Rel] = len(p.cs.Changes)
		p.cs.Changes = append(p.cs.Changes, Change{Path: path, Before: st})
	}
	if !batch.IsEdit(op.Op) {
		p.flush(path.Rel)
	}
	cur := p.current[path.Rel]

	var data []byte
	if batch.TakesContent(op.Op) {
		var ok bool
		if data, ok = content(op, p.jail, func(code result.Code, msg string) { p.fail(op, code, msg) }); !ok {
			return
		}
	}

	var next State
	switch op.Op {
	case "create":
		if cur.Exists {
			p.fail(op, result.AlreadyExists, "file already exists")
			return
		}
		next = State{Exists: true, Data: data, Mode: 0o644}
	case "overwrite":
		if !cur.Exists {
			p.fail(op, result.NotFound, "file does not exist")
			return
		}
		if stale(op, cur) {
			p.failStale(op, cur)
			return
		}
		next = State{Exists: true, Data: data, Mode: cur.Mode}
	case "replace", "replace_range", "delete_range", "insert_after", "append", "prepend":
		p.planEdit(op, path, cur, data)
		return
	case "remove":
		if !cur.Exists {
			p.fail(op, result.NotFound, "file does not exist")
			return
		}
		if stale(op, cur) {
			p.failStale(op, cur)
			return
		}
	}
	if limit := p.jail.Limits.WithDefaults().MaxFile; int64(len(next.Data)) > limit {
		p.fail(op, result.TooLarge, fmt.Sprintf("content is larger than the %d-byte limit", limit))
		return
	}
	if next.Exists {
		if msg := conflict(p.current, path.Rel); msg != "" {
			p.fail(op, result.NotAFile, msg)
			return
		}
	}
	if op.Mode != nil {
		next.Mode = *op.Mode
	}
	p.current[path.Rel] = next
	p.cs.Changes[p.slot[path.Rel]].After = next

	added, removed := diff.Counts(cur.Data, next.Data)
	file := result.File{Path: path.Rel, Op: op.Op, Added: added, Removed: removed}
	if next.Exists {
		h := hash.Short(next.Data)
		file.Hash = &h
	}
	p.cs.Files = append(p.cs.Files, file)
}

// planEdit validates an edit op and adds its edits to the path's open segment.
func (p *planner) planEdit(op batch.Op, path fsx.Path, cur State, payload []byte) {
	switch {
	case !cur.Exists:
		p.fail(op, result.NotFound, "file does not exist")
		return
	case stale(op, cur):
		p.failStale(op, cur)
		return
	case isBinary(cur.Data):
		p.fail(op, result.BinaryFile, "file looks binary (NUL byte near the start)")
		return
	}
	edits, fuzzyLines, e := resolveEdit(op.Index, op, cur, payload)
	if e != nil {
		p.errs = append(p.errs, *e)
		return
	}
	seg := p.pending[path.Rel]
	if seg == nil {
		seg = &segment{base: cur}
		p.pending[path.Rel] = seg
	}
	seg.add(op.Index, edits, len(p.cs.Files))
	added, removed := editCounts(cur.Data, edits)
	p.cs.Files = append(p.cs.Files, result.File{Path: path.Rel, Op: op.Op, Added: added, Removed: removed, Fuzzy: fuzzyLines != nil, MatchedLines: fuzzyLines})
}

// content returns the bytes op writes: its inline content, or the bytes of its content_file.
// content_file goes through the same jail, symlink and deny rules as any path.
func content(op batch.Op, j fsx.Jail, fail func(result.Code, string)) ([]byte, bool) {
	if op.Content != nil {
		return []byte(*op.Content), true
	}
	p, e := j.Resolve(op.ContentFile)
	if e != nil {
		fail(e.Code, "content_file: "+e.Msg)
		return nil, false
	}
	st, code, msg := load(p.Abs, j.Limits.WithDefaults().MaxFile)
	if code != "" {
		fail(code, "content_file: "+msg)
		return nil, false
	}
	if !st.Exists {
		fail(result.NotFound, "content_file does not exist")
		return nil, false
	}
	return st.Data, true
}

// conflict reports, in words, a file in this batch that shares rel's path as a parent or a child.
func conflict(current map[string]State, rel string) string {
	for other, st := range current {
		if !st.Exists || other == rel {
			continue
		}
		if strings.HasPrefix(rel, other+"/") {
			return "a parent of this path is a file in this batch: " + other
		}
		if strings.HasPrefix(other, rel+"/") {
			return "this path is a directory in this batch: " + other
		}
	}
	return ""
}

// headLines returns the first maxLines lines of b, without terminators, each cut to maxLineChars characters.
func headLines(b []byte) []string {
	const maxLines, maxLineChars = 20, 200
	var out []string
	for _, l := range text.SplitLines(b) {
		if len(out) == maxLines {
			break
		}
		s := strings.TrimSuffix(strings.TrimSuffix(string(l), "\n"), "\r")
		if r := []rune(s); len(r) > maxLineChars {
			s = string(r[:maxLineChars])
		}
		out = append(out, s)
	}
	return out
}

// stale reports whether op carries an if_hash that does not match cur.
func stale(op batch.Op, cur State) bool {
	return op.IfHash != "" && op.IfHash != hash.Short(cur.Data)
}

// load reads the starting state of abs; a missing file is State{}. A non-empty code means failure.
func load(abs string, limit int64) (State, result.Code, string) {
	info, err := os.Lstat(abs)
	if os.IsNotExist(err) {
		return State{}, "", ""
	}
	if errors.Is(err, syscall.ENOTDIR) {
		return State{}, result.NotAFile, "a parent of this path is a file"
	}
	if err != nil {
		return State{}, result.IOError, err.Error()
	}
	if !info.Mode().IsRegular() {
		return State{}, result.NotAFile, "path is not a regular file"
	}
	if info.Size() > limit {
		return State{}, result.TooLarge, fmt.Sprintf("file is larger than the %d-byte limit", limit)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return State{}, result.IOError, err.Error()
	}
	return State{Exists: true, Data: data, Mode: info.Mode().Perm()}, "", ""
}

// editCounts is the number of lines the edits add and remove. It diffs only the lines the edits
// touch, so the cost does not grow with the size of data. An edit that leaves its last line without
// a newline joins it to the next line, so the window then takes in that line too.
func editCounts(data []byte, edits []edit.Edit) (added, removed int) {
	sorted := append([]edit.Edit(nil), edits...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	for i := 0; i < len(sorted); {
		lo, hi := lineBounds(data, sorted[i].Span)
		var group []edit.Edit
		var after []byte
		for {
			for i < len(sorted) {
				if l, h := lineBounds(data, sorted[i].Span); l <= hi || len(group) == 0 {
					hi = max(hi, h)
					group = append(group, sorted[i])
					i++
					continue
				}
				break
			}
			shifted := make([]edit.Edit, len(group))
			for k, e := range group {
				e.Start, e.End = e.Start-lo, e.End-lo
				shifted[k] = e
			}
			after, _ = edit.Apply(data[lo:hi], shifted)
			if len(after) == 0 || after[len(after)-1] == '\n' || hi >= len(data) {
				break
			}
			_, hi = lineBounds(data, edit.Span{Start: hi, End: hi}) // take in the next line
		}
		a, r := diff.Counts(data[lo:hi], after)
		added, removed = added+a, removed+r
	}
	return added, removed
}

// lineBounds widens sp to whole lines: from the start of its first line to the end of its last.
// A span that ends just after a newline stops there.
func lineBounds(data []byte, sp edit.Span) (lo, hi int) {
	lo = bytes.LastIndexByte(data[:sp.Start], '\n') + 1
	hi = sp.End
	if sp.End == sp.Start || data[sp.End-1] != '\n' {
		if j := bytes.IndexByte(data[sp.End:], '\n'); j >= 0 {
			hi = sp.End + j + 1
		} else {
			hi = len(data)
		}
	}
	return lo, hi
}

// opOf is the index of the op an error is about; errors not tied to one op sort first.
func opOf(e result.Error) int {
	if e.Op == nil {
		return -1
	}
	return *e.Op
}
