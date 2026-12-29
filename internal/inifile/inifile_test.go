package inifile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSet(t *testing.T) {
	region := []Pair{{"region", "new"}}

	tests := []struct {
		name    string
		in      string
		section string
		pairs   []Pair
		want    string
	}{
		{"empty document", "", "a", region, "[a]\nregion = new\n"},
		{"new section", "[b]\nx = 1\n", "a", region, "[b]\nx = 1\n\n[a]\nregion = new\n"},
		{"no trailing newline", "[b]\nx = 1", "a", region, "[b]\nx = 1\n\n[a]\nregion = new\n"},
		{"replaced in place", "[a]\nregion=old\nx = 1\n", "a", region, "[a]\nregion = new\nx = 1\n"},
		{"added before the next section's comment", "[a]\nx = 1\n\n# about b\n[b]\ny = 2\n", "a", region, "[a]\nx = 1\nregion = new\n\n# about b\n[b]\ny = 2\n"},
		{"added to an empty last section", "[a]", "a", region, "[a]\nregion = new\n"},
		{"other section's key untouched", "[b]\nregion = old\n[a]\nregion = old\n", "a", region, "[b]\nregion = old\n[a]\nregion = new\n"},
		{
			"formatting survives",
			"# top\n[a]\nregion = old\ns3 =\n  max_concurrent_requests = 20\n  region = nested\n\n[b]\ncmd = \"/opt/my app\" --x # note\nq   = \"quoted\"\n",
			"a", region,
			"# top\n[a]\nregion = new\ns3 =\n  max_concurrent_requests = 20\n  region = nested\n\n[b]\ncmd = \"/opt/my app\" --x # note\nq   = \"quoted\"\n",
		},
		{"added after a nested block", "[a]\ns3 =\n  x = 1\n", "a", region, "[a]\ns3 =\n  x = 1\nregion = new\n"},
		{"indented keys are keys", "[a]\n  x = 1\n  region = old\n", "a", region, "[a]\n  x = 1\n  region = new\n"},
		{"repeated key dropped", "[a]\nregion = 1\nregion = 2\n", "a", region, "[a]\nregion = new\n"},
		{"repeated section", "[a]\nx = 1\n[a]\nregion = old\n", "a", region, "[a]\nx = 1\n[a]\nregion = new\n"},
		{"replaced value's continuation dropped", "[a]\nregion = old\n  more\nx = 1\n", "a", region, "[a]\nregion = new\nx = 1\n"},
		{"key case and header spaces", "[ a ]\nRegion : old\n", "a", region, "[ a ]\nregion = new\n"},
		{"CRLF", "[a]\r\nregion = old\r\n", "a", []Pair{{"region", "new"}, {"x", "1"}}, "[a]\r\nregion = new\r\nx = 1\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Set([]byte(tt.in), tt.section, tt.pairs)
			if err != nil {
				t.Fatalf("Set() error = %v", err)
			}

			if string(got) != tt.want {
				t.Errorf("Set() = %q, want %q", got, tt.want)
			}

			again, err := Set(got, tt.section, tt.pairs)
			if err != nil {
				t.Fatalf("second Set() error = %v", err)
			}

			if string(again) != string(got) {
				t.Errorf("second Set() = %q, want it unchanged", again)
			}
		})
	}
}

func TestSetRejectsInjection(t *testing.T) {
	for _, section := range []string{"", "a]\nx = 1", "a]b"} {
		if _, err := Set(nil, section, nil); err == nil {
			t.Errorf("Set() accepted section %q", section)
		}
	}

	if _, err := Set(nil, "a", []Pair{{"k", "v\nx = 1"}}); err == nil {
		t.Error("Set() accepted a value with a line break")
	}
}

func TestSetFile(t *testing.T) {
	dir := t.TempDir()

	for _, path := range []string{"", filepath.Join(dir, "missing")} {
		got, err := SetFile(path, "a", []Pair{{"k", "v"}})
		if err != nil || string(got) != "[a]\nk = v\n" {
			t.Errorf("SetFile(%q) = %q, %v", path, got, err)
		}
	}

	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("[b]\nx = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := SetFile(path, "a", []Pair{{"k", "v"}})
	if err != nil || string(got) != "[b]\nx = 1\n\n[a]\nk = v\n" {
		t.Errorf("SetFile() = %q, %v", got, err)
	}

	// A file that cannot be read must not be treated as an empty one.
	if _, err := SetFile(dir, "a", nil); err == nil {
		t.Error("SetFile() accepted an unreadable path")
	}
}
