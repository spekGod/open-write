package cli

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/spekGod/open-write/internal/batch"
	"github.com/spekGod/open-write/internal/result"
)

func helpOut(t *testing.T) map[string]any {
	t.Helper()
	out, code := run(t, t.TempDir(), "", "help")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	m := decode(t, out)
	if m["ok"] != true || m["version"] != Version {
		t.Fatalf("help = %s", out)
	}
	return m
}

func names(t *testing.T, v any, key string) []string {
	t.Helper()
	var out []string
	for _, e := range v.([]any) {
		out = append(out, e.(map[string]any)[key].(string))
	}
	sort.Strings(out)
	return out
}

func TestHelpListsEveryOpTheParserKnows(t *testing.T) {
	m := helpOut(t)
	if got, want := names(t, m["ops"], "op"), batch.OpNames(); !reflect.DeepEqual(got, want) {
		t.Errorf("help ops = %v, want %v", got, want)
	}
	for _, o := range m["ops"].([]any) {
		op := o.(map[string]any)
		if req, _ := op["required"].([]any); len(req) == 0 {
			t.Errorf("%v has no required fields listed", op["op"])
		}
	}
}

func TestHelpGivesEveryCommandAndOpASummary(t *testing.T) {
	m := helpOut(t)
	for _, c := range m["commands"].([]any) {
		if s, _ := c.(map[string]any)["summary"].(string); s == "" {
			t.Errorf("command %v has no summary", c.(map[string]any)["name"])
		}
	}
	for _, o := range m["ops"].([]any) {
		if s, _ := o.(map[string]any)["summary"].(string); s == "" {
			t.Errorf("op %v has no summary", o.(map[string]any)["op"])
		}
	}
}

func TestHelpListsEveryCommandAndShortcut(t *testing.T) {
	want := []string{"apply", "hash", "help", "journal", "mcp", "redo", "undo", "version"}
	for name := range shortcuts {
		want = append(want, name)
	}
	sort.Strings(want)
	m := helpOut(t)
	if got := names(t, m["commands"], "name"); !reflect.DeepEqual(got, want) {
		t.Errorf("help commands = %v, want %v", got, want)
	}
	for _, c := range m["commands"].([]any) {
		if u, _ := c.(map[string]any)["usage"].(string); u == "" {
			t.Errorf("%v has no usage", c)
		}
	}
}

func TestHelpListsEveryErrorCodeAndExitClass(t *testing.T) {
	m := helpOut(t)
	var got []string
	for _, c := range m["codes"].([]any) {
		got = append(got, c.(string))
	}
	var want []string
	for _, c := range result.Codes {
		want = append(want, string(c))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("help codes = %v, want %v", got, want)
	}
	exits := m["exit_codes"].(map[string]any)
	for _, k := range []string{"0", "1", "2", "3", "4"} {
		if s, _ := exits[k].(string); s == "" {
			t.Errorf("exit code %s has no description", k)
		}
	}
}

func TestHelpNeedsNoWorkspaceAndCreatesNothingAndTakesNoArguments(t *testing.T) {
	dir := t.TempDir() // not a repository
	if _, code := run(t, dir, "", "help"); code != 0 {
		t.Errorf("exit %d", code)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("help created %v", entries)
	}
	if out, code := run(t, dir, "", "help", "extra"); code != 2 || firstCode(t, out) != "invalid_field" {
		t.Errorf("help extra: exit %d: %s", code, out)
	}
}

func TestHelpDescribesTheShapeOfEveryField(t *testing.T) {
	m := helpOut(t)
	fields, _ := m["fields"].(map[string]any)
	if len(fields) == 0 {
		t.Fatalf("help has no fields section: %v", m)
	}
	for _, o := range m["ops"].([]any) {
		op := o.(map[string]any)
		for _, key := range []string{"required", "optional"} {
			list, _ := op[key].([]any)
			for _, f := range list {
				for _, name := range strings.Split(strings.SplitN(f.(string), " (", 2)[0], "|") {
					if s, _ := fields[name].(string); s == "" {
						t.Errorf("op %v lists field %q with no shape in help", op["op"], name)
					}
				}
			}
		}
	}
	if s, _ := fields["lines"].(string); !strings.Contains(s, "[3,5]") {
		t.Errorf("lines shape = %q, want an array example like [3,5]", s)
	}
}

func TestHelpSaysAppendEndsAnUnterminatedLine(t *testing.T) {
	m := helpOut(t)
	for _, o := range m["ops"].([]any) {
		op := o.(map[string]any)
		if op["op"] == "append" && !strings.Contains(op["summary"].(string), "newline") {
			t.Errorf("append summary = %q, want it to mention the newline rule", op["summary"])
		}
	}
}
