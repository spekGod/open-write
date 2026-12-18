package result

// JournalSummary is one line of the journal command's list.
type JournalSummary struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	State      string `json:"state"`
	Created    string `json:"created"`
	Ops        int    `json:"ops"`
	Files      int    `json:"files"`
	Reverts    string `json:"reverts,omitempty"`
	RevertedBy string `json:"reverted_by,omitempty"`
}

// JournalFile is one file of a journal entry shown in detail. Restorable says whether the
// previous content was stored, so an undo can put it back.
type JournalFile struct {
	Path       string `json:"path"`
	Op         string `json:"op"`
	PrevHash   string `json:"prev_hash,omitempty"`
	NewHash    string `json:"new_hash,omitempty"`
	Restorable bool   `json:"restorable"`
}

// JournalDetail is one journal entry with its files.
type JournalDetail struct {
	ID         string        `json:"id"`
	Kind       string        `json:"kind"`
	State      string        `json:"state"`
	Created    string        `json:"created"`
	Ops        int           `json:"ops"`
	Reverts    string        `json:"reverts,omitempty"`
	RevertedBy string        `json:"reverted_by,omitempty"`
	Files      []JournalFile `json:"files"`
}

// JournalList is the result of `journal`: every entry, newest first.
type JournalList struct {
	OK      bool             `json:"ok"`
	Root    string           `json:"root"`
	Entries []JournalSummary `json:"entries"`
}

// JournalShow is the result of `journal ID`.
type JournalShow struct {
	OK    bool          `json:"ok"`
	Root  string        `json:"root"`
	Entry JournalDetail `json:"entry"`
}
