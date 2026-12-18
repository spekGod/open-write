package ops

import (
	"bytes"

	"github.com/spekGod/open-write/internal/diff"
	"github.com/spekGod/open-write/internal/result"
)

// WithDiffs returns a copy of cs.Files for a dry run. The first entry of each path carries a
// unified diff of that path's net change; later entries of the same path and paths with no net
// change carry none. Binary content is reported as "Binary files ... differ" instead of dumped.
func (cs ChangeSet) WithDiffs() []result.File {
	files := append([]result.File(nil), cs.Files...)
	for _, ch := range cs.Changes {
		d := unifiedDiff(ch)
		if d == "" {
			continue
		}
		for i := range files {
			if files[i].Path == ch.Path.Rel {
				files[i].Diff = d
				break
			}
		}
	}
	return files
}

func unifiedDiff(ch Change) string {
	oldName, newName := "a/"+ch.Path.Rel, "b/"+ch.Path.Rel
	if !ch.Before.Exists {
		oldName = "/dev/null"
	}
	if !ch.After.Exists {
		newName = "/dev/null"
	}
	if bytes.Equal(ch.Before.Data, ch.After.Data) {
		return ""
	}
	if isBinary(ch.Before.Data) || isBinary(ch.After.Data) {
		return "Binary files " + oldName + " and " + newName + " differ\n"
	}
	return diff.Unified(oldName, newName, ch.Before.Data, ch.After.Data)
}
