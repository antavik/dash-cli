package dashapitest

import (
	"io/fs"
	"testing"
)

// A handler value that is not a fixture, Block or the big page must be an
// error, so newFake fails the test at construction instead of serving a 404
// that a test expecting page_404 or enable_fts_404 would accept.
func TestResolve(t *testing.T) {
	entries, err := fs.ReadDir(testdata, "testdata")
	if err != nil {
		t.Fatal(err)
	}
	valid := []string{Block, bigPage}
	for _, e := range entries {
		valid = append(valid, e.Name())
	}
	if len(valid) == 2 {
		t.Fatal("no fixtures embedded")
	}
	for _, name := range valid {
		t.Run(name, func(t *testing.T) {
			if _, err := resolve(name); err != nil {
				t.Errorf("resolve(%q) error = %v, want nil", name, err)
			}
		})
	}

	for _, name := range []string{"no_such_fixture", "health200", "", "enable_fts_4044"} {
		t.Run("invalid "+name, func(t *testing.T) {
			if _, err := resolve(name); err == nil {
				t.Errorf("resolve(%q) error = nil, want an error", name)
			}
		})
	}
}
