package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"

	"github.com/tailscale/hujson"
)

// Claude Desktop has no CLI: dash-cli edits claude_desktop_config.json itself,
// touching only mcpServers["dash-api"]. The app writes its own keys into the
// same file and may rewrite it while running, hence the Note to quit it first
// and the re-read before every write.
const (
	desktopName        = "Claude Desktop"
	desktopConfigFile  = "claude_desktop_config.json"
	desktopSkillReason = "skills come from your claude.ai account"
	desktopNoteText    = "quit Claude Desktop before continuing"

	// desktopServersKey is the top-level key holding Claude Desktop's servers.
	desktopServersKey = "mcpServers"
	desktopServersPtr = "/" + desktopServersKey
	desktopServerPtr  = desktopServersPtr + "/" + ServerName
	// desktopHandKey is the entry a failed write tells the user to edit by hand.
	desktopHandKey = desktopServersKey + "." + ServerName
)

// patchOp is one RFC 6902 JSON Patch operation.
type patchOp struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value,omitempty"`
}

// desktopEntry is dash-cli's stdio server entry in Claude Desktop's config.
// Claude Desktop takes no "type"; the command must be absolute (the app has
// no shell PATH).
type desktopEntry struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// detectDesktop returns Claude Desktop, found when its config directory
// exists: ~/Library/Application Support/Claude on darwin, Claude under
// xdgConfigHome on linux; never on any other GOOS. Path is the config file in
// that directory, which need not exist yet. Nothing is run or created.
func detectDesktop(env Env) Agent {
	a := Agent{ID: desktopID, Name: desktopName, NoSkill: desktopSkillReason, Note: desktopNoteText}
	var base string
	switch env.GOOS {
	case "darwin":
		base = filepath.Join(env.Home, "Library", "Application Support")
	case "linux":
		base = xdgConfigHome(env)
	default:
		return a
	}
	dir := filepath.Join(base, "Claude")
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		a.Path = filepath.Join(dir, desktopConfigFile)
	}
	return a
}

// addDesktopServer sets mcpServers["dash-api"] in Claude Desktop's config file
// at path to {"command": exe, "args": ["mcp"]}, removing any existing dash-api
// entries first and leaving every other byte as it was. A missing file is
// created (0600, never through an existing path such as a dangling symlink);
// an empty one counts as {}. A file failing checkDesktopConfig is left alone.
func addDesktopServer(path, exe string) error {
	orig, err := os.ReadFile(path) //nolint:gosec // G304: path is Claude Desktop's config file, from its config directory
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return fmt.Errorf("%s: %w", path, err)
	}
	src := orig
	if len(bytes.TrimSpace(src)) == 0 {
		src = []byte("{}")
	}
	if err := checkDesktopConfig(src); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	out, err := setDesktopEntry(src, exe)
	if err != nil {
		return fmt.Errorf("%s: %w; add %q by hand", path, err, desktopHandKey)
	}

	if missing {
		err = createFile(path, out)
	} else {
		if err := unchangedSince(path, orig); err != nil {
			return err
		}
		err = replaceFile(path, out)
	}
	if err != nil {
		return fmt.Errorf("%s: %w; add %q by hand", path, err, desktopHandKey)
	}
	return nil
}

// setDesktopEntry returns the config src (checked by checkDesktopConfig) with
// every mcpServers["dash-api"] member removed and dash-cli's entry for exe
// added, checking that the result is valid JSON holding exactly that entry.
func setDesktopEntry(src []byte, exe string) ([]byte, error) {
	v, err := hujson.Parse(bytes.Clone(src))
	if err != nil {
		return nil, err
	}
	remove, err := json.Marshal([]patchOp{{Op: "remove", Path: desktopServerPtr}})
	if err != nil {
		return nil, err
	}
	for n := 0; n < maxDuplicates && v.Find(desktopServerPtr) != nil; n++ {
		if err := v.Patch(remove); err != nil {
			return nil, err
		}
	}
	if v.Find(desktopServerPtr) != nil {
		return nil, fmt.Errorf("more than %d %q entries", maxDuplicates, ServerName)
	}

	entry := desktopEntry{Command: exe, Args: []string{"mcp"}}
	add := patchOp{Op: "add", Path: desktopServerPtr, Value: entry}
	if v.Find(desktopServersPtr) == nil {
		add = patchOp{Op: "add", Path: desktopServersPtr, Value: map[string]desktopEntry{ServerName: entry}}
	}
	patch, err := json.Marshal([]patchOp{add})
	if err != nil {
		return nil, err
	}
	if err := v.Patch(patch); err != nil {
		return nil, err
	}

	out := v.Pack()
	if err := checkDesktopEntry(out, exe); err != nil {
		return nil, fmt.Errorf("edit check failed: %w", err)
	}
	return out, nil
}

// checkDesktopEntry checks that out is a valid config holding exactly one
// mcpServers["dash-api"], decoding to exactly dash-cli's entry for exe.
func checkDesktopEntry(out []byte, exe string) error {
	if err := checkDesktopConfig(out); err != nil {
		return err
	}
	v, err := hujson.Parse(bytes.Clone(out))
	if err != nil {
		return err
	}
	servers := v.Find(desktopServersPtr)
	if servers == nil {
		return fmt.Errorf("no %q", desktopServersKey)
	}
	if n := countMembers(servers, ServerName); n != 1 {
		return fmt.Errorf("%d %q entries, want 1", n, ServerName)
	}
	got := v.Find(desktopServerPtr)
	if got == nil {
		return fmt.Errorf("no %q entry", ServerName)
	}
	var decoded any
	if err := json.Unmarshal(got.Pack(), &decoded); err != nil {
		return err
	}
	want := map[string]any{"command": exe, "args": []any{"mcp"}}
	if !reflect.DeepEqual(decoded, want) {
		return fmt.Errorf("%q entry is %s", ServerName, got.Pack())
	}
	return nil
}

// checkDesktopConfig checks that b is something dash-cli may edit as Claude
// Desktop's config: plain JSON (no comments or trailing commas), an object at
// the top level, with at most one "mcpServers" member, which is an object.
func checkDesktopConfig(b []byte) error {
	if !json.Valid(b) {
		return errors.New("not valid JSON")
	}
	v, err := hujson.Parse(bytes.Clone(b))
	if err != nil {
		return err
	}
	obj, ok := v.Value.(*hujson.Object)
	if !ok {
		return errors.New("top level is not a JSON object")
	}
	if n := countMembers(&v, desktopServersKey); n > 1 {
		return fmt.Errorf("%q appears %d times", desktopServersKey, n)
	}
	for _, m := range obj.Members {
		if memberName(m) == desktopServersKey && m.Value.Value.Kind() != '{' {
			return fmt.Errorf("%q is not a JSON object", desktopServersKey)
		}
	}
	return nil
}

// countMembers returns how many members of the object v are named name
// (compared unescaped); 0 when v is not an object.
func countMembers(v *hujson.Value, name string) int {
	obj, ok := v.Value.(*hujson.Object)
	if !ok {
		return 0
	}
	n := 0
	for _, m := range obj.Members {
		if memberName(m) == name {
			n++
		}
	}
	return n
}

// memberName returns the unescaped name of an object member.
func memberName(m hujson.ObjectMember) string {
	lit, ok := m.Name.Value.(hujson.Literal)
	if !ok {
		return ""
	}
	return lit.String()
}

// unchangedSince checks, right before a write, that the file at path still
// holds orig: Claude Desktop may rewrite its config while it runs.
func unchangedSince(path string, orig []byte) error {
	cur, err := os.ReadFile(path) //nolint:gosec // G304: path is Claude Desktop's config file, from its config directory
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if !bytes.Equal(cur, orig) {
		return fmt.Errorf("%s: Claude Desktop changed the file meanwhile; quit Claude Desktop and run again", path)
	}
	return nil
}

// createFile creates a new file at path (mode 0600) holding data. It fails
// when anything, even a dangling symlink, is already at path; a partly
// written file is removed.
func createFile(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: path is Claude Desktop's config file, from its config directory
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(path)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return f.Close()
}
