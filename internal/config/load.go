package config

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/spekGod/open-write/internal/result"
)

// FileName is the optional config file at the workspace root (spec section 11).
const FileName = ".open-write.json"

// The limits used when there is no config file (spec sections 6, 11 and 12).
const (
	DefaultMaxFile       = 67108864
	DefaultMaxStoredFile = 5242880
	DefaultKeep          = 50
)

// Limits are the size and retention limits a config can change.
type Limits struct {
	MaxFile       int64 // the largest file open-write will read or edit, in bytes
	MaxStoredFile int64 // the largest previous file whose content the journal stores, in bytes
	Keep          int   // how many journal entries are kept
}

// WithDefaults returns l with each unset (zero) limit replaced by its default, so code given a
// Jail that never saw a config file still has sane limits.
func (l Limits) WithDefaults() Limits {
	if l.MaxFile == 0 {
		l.MaxFile = DefaultMaxFile
	}
	if l.MaxStoredFile == 0 {
		l.MaxStoredFile = DefaultMaxStoredFile
	}
	if l.Keep == 0 {
		l.Keep = DefaultKeep
	}
	return l
}

// Settings is everything a config file sets.
type Settings struct {
	Policy Policy
	Limits Limits
}

// Defaults returns the settings used when there is no config file.
func Defaults() Settings {
	return Settings{
		Policy: Default(),
		Limits: Limits{MaxFile: DefaultMaxFile, MaxStoredFile: DefaultMaxStoredFile, Keep: DefaultKeep},
	}
}

type fileJSON struct {
	Allow        []string `json:"allow"`
	Deny         []string `json:"deny"`
	MaxFileBytes *int64   `json:"max_file_bytes"`
	Journal      *struct {
		Keep              *int   `json:"keep"`
		MaxEntryFileBytes *int64 `json:"max_entry_file_bytes"`
	} `json:"journal"`
}

// Load reads root/.open-write.json. A missing file gives Defaults. A file that is not a regular
// file, is not valid JSON, has an unknown key, a wrong type or a non-positive limit fails with
// invalid_field: a config that cannot be trusted must not be half applied.
func Load(root string) (Settings, *result.Error) {
	path := filepath.Join(root, FileName)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Defaults(), nil
	}
	bad := func(msg string) (Settings, *result.Error) {
		return Settings{}, &result.Error{Code: result.InvalidField, Msg: FileName + ": " + msg}
	}
	if err != nil {
		return bad(err.Error())
	}
	if !info.Mode().IsRegular() {
		return bad("must be a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return bad(err.Error())
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return bad("must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f fileJSON
	if err := dec.Decode(&f); err != nil {
		return bad(err.Error())
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad("unexpected data after the config")
	}

	for key, patterns := range map[string][]string{"allow": f.Allow, "deny": f.Deny} {
		for _, pat := range patterns {
			if err := checkPattern(pat); err != nil {
				return bad(key + " pattern " + strconv.Quote(pat) + ": " + err.Error())
			}
		}
	}

	s := Defaults()
	s.Policy.Allow, s.Policy.Deny = f.Allow, f.Deny
	if f.MaxFileBytes != nil {
		if *f.MaxFileBytes < 1 {
			return bad("max_file_bytes must be 1 or more")
		}
		s.Limits.MaxFile = *f.MaxFileBytes
	}
	if j := f.Journal; j != nil {
		if j.Keep != nil {
			if *j.Keep < 1 {
				return bad("journal.keep must be 1 or more")
			}
			s.Limits.Keep = *j.Keep
		}
		if j.MaxEntryFileBytes != nil {
			if *j.MaxEntryFileBytes < 1 {
				return bad("journal.max_entry_file_bytes must be 1 or more")
			}
			s.Limits.MaxStoredFile = *j.MaxEntryFileBytes
		}
	}
	return s, nil
}
