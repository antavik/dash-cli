package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/tailscale/hujson"
)

const opencodeServersPtr = "/mcp/servers"

// maxDuplicates caps the dash-api entries (JSONC and hujson allow duplicate
// keys) a config file may hold for uninstall to edit it; more must be removed
// by hand.
const maxDuplicates = 10

// ours reports whether an MCP server entry was added by dash-cli: a
// "dash-cli" command whose first argument is "mcp". Later args are ignored
// because the docs show adding flags (e.g. "mcp -format markdown").
func ours(command string, args []string) bool {
	return filepath.Base(command) == "dash-cli" && len(args) >= 1 && args[0] == "mcp"
}

// object decodes the JSON object b. Keys match exactly, the last duplicate
// winning, as in the agents' own parsers; struct tags would match them
// case-insensitively. ok is false when b is not an object, but null decodes
// to a nil map.
func object(b []byte) (map[string]json.RawMessage, bool) {
	var obj map[string]json.RawMessage
	err := json.Unmarshal(b, &obj)
	return obj, err == nil
}

// member decodes obj[key] into a T; ok is false if it is missing or not a T.
func member[T any](obj map[string]json.RawMessage, key string) (v T, ok bool) {
	raw, found := obj[key]
	if !found || json.Unmarshal(raw, &v) != nil {
		return v, false
	}
	return v, true
}

// stdioEntryOurs reports whether b, a Claude Code or Claude Desktop entry
// ({"command": "...", "args": [...]}), was added by dash-cli. A malformed
// entry is not.
func stdioEntryOurs(b []byte) bool {
	e, _ := object(b)
	command, okCommand := member[string](e, "command")
	args, okArgs := member[[]string](e, "args")
	return okCommand && okArgs && ours(command, args)
}

// opencodeEntryOurs is stdioEntryOurs for opencode's {"command": [...]} shape.
func opencodeEntryOurs(b []byte) bool {
	e, _ := object(b)
	command, ok := member[[]string](e, "command")
	return ok && len(command) > 0 && ours(command[0], command[1:])
}

// UninstallResult is the outcome of uninstalling from one agent. A step with
// nothing to remove has its Removed field false and its error nil. MCPRemoved
// and MCPErr may both be set when only some opencode config files were cleaned.
type UninstallResult struct {
	Agent      Agent
	MCPRemoved bool
	MCPErr     error
	// MCPForeign lists the config files where a dash-api entry not added by
	// dash-cli was left in place; that alone is not a failure.
	MCPForeign   []string
	SkillPath    string // SKILL.md path looked at (set whenever it could be computed)
	SkillRemoved bool
	SkillErr     error
}

// Failed reports whether either step failed.
func (r UninstallResult) Failed() bool {
	return r.MCPErr != nil || r.SkillErr != nil
}

// Uninstall removes dash-cli's dash-api MCP server and then the dash-docs
// skill (unless a.NoSkill is set) from a found agent; a.NoMCP is ignored.
// Step independence, not-found and ctx handling match Install. Only entries
// dash-cli added (see ours) are removed: Claude Code's with "claude mcp
// remove -s user", opencode's and Claude Desktop's by editing their config
// files in place, keeping comments, since neither has a remove command.
func Uninstall(ctx context.Context, env Env, a Agent) UninstallResult {
	res := UninstallResult{Agent: a}
	if a.Path == "" {
		err := fmt.Errorf("%s not found", a.Name)
		res.MCPErr, res.SkillErr = err, err
		return res
	}

	if err := ctx.Err(); err != nil {
		res.MCPErr = fmt.Errorf("MCP server not removed: %w", err)
	} else {
		res.MCPRemoved, res.MCPForeign, res.MCPErr = removeServer(ctx, env, a)
	}
	if a.NoSkill != "" {
		return res
	}

	path, err := skillPath(env, a)
	if err != nil {
		res.SkillErr = err
		return res
	}
	res.SkillPath = path
	if err := ctx.Err(); err != nil {
		res.SkillErr = fmt.Errorf("skill not removed: %w", err)
		return res
	}
	res.SkillRemoved, res.SkillErr = removeSkill(path)
	return res
}

// removeServer reports whether anything was removed and which config files
// kept a foreign dash-api entry.
func removeServer(ctx context.Context, env Env, a Agent) (removed bool, foreign []string, err error) {
	switch a.ID {
	case claudeID:
		return removeClaudeServer(ctx, env, a.Path)
	case desktopID:
		removed, kept, err := removeJSONEntry(a.Path, desktopServersPtr, desktopHandKey, true, stdioEntryOurs)
		if kept {
			foreign = []string{a.Path}
		}
		return removed, foreign, err
	case opencodeID:
		return removeOpencodeServers(env)
	default:
		return false, nil, fmt.Errorf("unknown agent %q", a.ID)
	}
}

// removeClaudeServer runs "claude mcp remove -s user dash-api" unless
// .claude.json parses with no top-level dash-api entry and there is no legacy
// .config.json (which Claude may read instead). A foreign entry in
// .claude.json is reported and nothing is run, whatever the legacy file
// holds, since the CLI would delete it. Files are only read. A failed remove
// with no .claude.json means nothing to remove, unless it timed out or was
// canceled.
func removeClaudeServer(ctx context.Context, env Env, path string) (bool, []string, error) {
	cfg, err := claudeJSONPath(env)
	if err != nil {
		return false, nil, err
	}
	dir, err := claudeConfigDir(env)
	if err != nil {
		return false, nil, err
	}
	b, err := os.ReadFile(cfg) //nolint:gosec // G304: cfg is Claude's config file, from $CLAUDE_CONFIG_DIR or the home directory; it is only read
	missing := errors.Is(err, fs.ErrNotExist)
	if err == nil {
		switch claudeServer(b) {
		case claudeForeign:
			return false, []string{cfg}, nil
		case claudeNone:
			if _, legacyErr := os.Stat(filepath.Join(dir, ".config.json")); legacyErr != nil {
				return false, nil, nil
			}
		}
	}

	if _, err := env.Run(ctx, path, "mcp", "remove", "-s", "user", ServerName); err != nil {
		stopped := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
		if missing && !stopped {
			return false, nil, nil
		}
		return false, nil, err
	}
	return true, nil, nil
}

// claudeJSONPath returns .claude.json in $CLAUDE_CONFIG_DIR when it is set,
// else in the home directory (not in ~/.claude).
func claudeJSONPath(env Env) (string, error) {
	if env.Getenv("CLAUDE_CONFIG_DIR") == "" {
		return filepath.Join(env.Home, ".claude.json"), nil
	}
	dir, err := claudeConfigDir(env) // checks that it is absolute
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".claude.json"), nil
}

// claudeEntry is what a .claude.json holds under mcpServers["dash-api"].
type claudeEntry int

const (
	claudeNone    claudeEntry = iota // no dash-api entry
	claudeOurs                       // dash-cli's entry, or the file can't be parsed
	claudeForeign                    // an entry dash-cli did not add
)

// claudeServer classifies the user-scope dash-api entry in .claude.json
// content b. Unparsable content counts as claudeOurs so Claude's CLI still
// removes it. Keys are matched exactly (see object).
func claudeServer(b []byte) claudeEntry {
	cfg, ok := object(b)
	if !ok {
		return claudeOurs
	}
	raw, ok := cfg["mcpServers"]
	if !ok {
		return claudeNone
	}
	servers, ok := object(raw)
	if !ok {
		return claudeOurs
	}
	entry, ok := servers[ServerName]
	switch {
	case !ok:
		return claudeNone
	case stdioEntryOurs(entry):
		return claudeOurs
	default:
		return claudeForeign
	}
}

// removeOpencodeServers cleans each existing opencode global config file. It
// reports whether any changed and which kept a foreign entry, and joins the
// per-file errors.
func removeOpencodeServers(env Env) (bool, []string, error) {
	dir := opencodeConfigDir(env)
	var removed bool
	var foreign []string
	var errs []error
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		path := filepath.Join(dir, name)
		ok, kept, err := removeJSONEntry(path, opencodeServersPtr, "mcp.servers."+ServerName, false, opencodeEntryOurs)
		removed = removed || ok
		if kept {
			foreign = append(foreign, path)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return removed, foreign, errors.Join(errs...)
}

// removeJSONEntry removes every dash-api member that isOurs accepts (given
// as standard JSON) from the object at serversPtr in the JSONC file at path,
// keeping all other bytes, comments included. It reports whether any was
// removed and whether a foreign one was kept. A missing, empty, unparsable or
// entry-less file is left untouched; one with more than maxDuplicates
// dash-api members is refused. Errors name handKey, the dotted key to remove
// by hand, where that is the way out.
//
// strict applies Claude Desktop's rules: the file must pass
// checkDesktopConfig, the result must be valid JSON, and the file is replaced
// only if it still holds the bytes that were read.
func removeJSONEntry(path, serversPtr, handKey string, strict bool, isOurs func([]byte) bool) (removed, foreign bool, err error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: path is an agent's config file, from its config directory
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", path, err)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return false, false, nil
	}
	if strict {
		if err := checkDesktopConfig(b); err != nil {
			return false, false, fmt.Errorf("%s: %w", path, err)
		}
	}

	v, err := hujson.Parse(bytes.Clone(b))
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", path, err)
	}
	servers := v.Find(serversPtr)
	if servers == nil {
		return false, false, nil
	}
	if n := countMembers(servers, ServerName); n > maxDuplicates {
		return false, false, fmt.Errorf("%s: more than %d %q entries; remove %q by hand", path, maxDuplicates, ServerName, handKey)
	}

	mine, foreign := renameOurs(servers, isOurs)
	if len(mine) == 0 {
		return false, foreign, nil
	}
	for _, name := range mine {
		patch, err := json.Marshal([]patchOp{{Op: "remove", Path: serversPtr + "/" + name}})
		if err != nil {
			return false, foreign, fmt.Errorf("%s: %w", path, err)
		}
		if err := v.Patch(patch); err != nil {
			return false, foreign, fmt.Errorf("%s: %w; remove %q by hand", path, err, handKey)
		}
	}

	out := v.Pack()
	if strict {
		if !json.Valid(out) {
			return false, foreign, fmt.Errorf("%s: edit produced invalid JSON; remove %q by hand", path, handKey)
		}
		if err := unchangedSince(path, b); err != nil {
			return false, foreign, err
		}
	}
	if err := replaceFile(path, out); err != nil {
		return false, foreign, fmt.Errorf("%s: %w; remove %q by hand", path, err, handKey)
	}
	return true, foreign, nil
}

// renameOurs gives each dash-api member that isOurs accepts a unique fresh
// name and returns those names in order; foreign is whether any was rejected.
// A JSON pointer (and so a hujson patch) reaches only the first member of a
// name, so renaming lets each of ours be removed alone. A value that fails to
// standardize counts as foreign.
func renameOurs(servers *hujson.Value, isOurs func([]byte) bool) (mine []string, foreign bool) {
	obj, ok := servers.Value.(*hujson.Object)
	if !ok {
		return nil, false
	}
	used := make(map[string]bool, len(obj.Members))
	for _, m := range obj.Members {
		used[memberName(m)] = true
	}
	for i := range obj.Members {
		m := &obj.Members[i]
		if memberName(*m) != ServerName {
			continue
		}
		std, err := hujson.Standardize(m.Value.Pack())
		if err != nil || !isOurs(std) {
			foreign = true
			continue
		}
		name := freshName(used)
		used[name] = true
		m.Name.Value = hujson.String(name)
		mine = append(mine, name)
	}
	return mine, foreign
}

// freshName returns an unused member name that needs no JSON pointer escaping.
func freshName(used map[string]bool) string {
	for i := 0; ; i++ {
		if name := fmt.Sprintf("%s-remove-%d", ServerName, i); !used[name] {
			return name
		}
	}
}

// replaceFile atomically replaces the file at path, or its symlink target so
// the symlink survives, by renaming over it a synced temp file with the
// target's permissions and owner. A read-only target is refused, since a
// rename would replace it anyway. On failure the target is unchanged.
func replaceFile(path string, data []byte) (err error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o200 == 0 {
		return errors.New("file is read-only")
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	// Keep the owner, e.g. under sudo; only root can change it, so a failure
	// for anyone else, who already owns the file, is ignored.
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		_ = tmp.Chown(int(st.Uid), int(st.Gid))
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

// removeSkill removes the SKILL.md at path and reports whether it did. Its
// directory goes too if it is a real directory (not a symlink) left empty;
// cleanup errors are ignored.
func removeSkill(path string) (bool, error) {
	if err := os.Remove(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("remove skill: %w", err)
	}
	dir := filepath.Dir(path)
	if info, err := os.Lstat(dir); err == nil && info.IsDir() {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			_ = os.Remove(dir)
		}
	}
	return true, nil
}
