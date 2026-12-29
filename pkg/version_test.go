package pkg

import "testing"

func TestDisplayVersion(t *testing.T) {
	old := Version
	t.Cleanup(func() { Version = old })

	Version = "1.2.3"
	if got := DisplayVersion(); got != "1.2.3" {
		t.Errorf("DisplayVersion() = %q, want the ldflags version", got)
	}

	// Cobra adds --version only for a non-empty version.
	Version = ""
	if got := DisplayVersion(); got == "" {
		t.Error("DisplayVersion() is empty without ldflags")
	}
}
