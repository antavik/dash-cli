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

// opencodeServersPtr is the JSON pointer of the object holding dash-cli's
// entry in an opencode config (opencode v2 shape; install never writes the v1
// "mcp.<name>" shape).
const opencodeServersPtr = "/mcp/servers"

// maxDuplicates bounds how many same-named dash-api entries one config file
// may hold for uninstall to edit it (JSONC, and the JSON hujson parses, allow
// duplicate keys); more are left for the user to remove by hand.
const maxDuplicates = 10

// ours reports whether an MCP server entry running command with args was
// added by dash-cli: the command is a "dash-cli" binary and its first argument
// is "mcp". Only args[0] is checked because the README and migration guide
// document adding flags after it (e.g. "mcp -format markdown"). Uninstall
// leaves any other dash-api entry in place.
func ours(command string, args []string) bool {
	return filepath.Base(command) == "dash-cli" && len(args) >= 1 && args[0] == "mcp"
}

// object decodes the JSON object b. Keys are matched exactly, the last
// duplicate winning, as the agents' own JSON parsers do; encoding/json's
// struct tags would match them case-insensitively. ok is false when b is not
// an object (JSON null decodes to a nil map).
func object(b []byte) (map[string]json.RawMessage, bool) {
	var obj map[string]json.RawMessage
	err := json.Unmarshal(b, &obj)
	return obj, err == nil
}

// member decodes obj[key] into a T. ok is false when the member is missing
// or is not a T.
func member[T any](obj map[string]json.RawMessage, key string) (v T, ok bool) {
	raw, found := obj[key]
	if !found || json.Unmarshal(raw, &v) != nil {
		return v, false
	}
	return v, true
}

// stdioEntryOurs reports whether the JSON entry b, in Claude Code's or Claude
// Desktop's shape ({"command": "...", "args": [...]}), was added by dash-cli.
// An entry that is not an object, or whose command or args is missing or
// ill-typed, is not.
func stdioEntryOurs(b []byte) bool {
	e, _ := object(b)
	command, okCommand := member[string](e, "command")
	args, okArgs := member[[]string](e, "args")
	return okCommand && okArgs && ours(command, args)
}

// opencodeEntryOurs reports whether the JSON entry b, in opencode's shape
// ({"command": ["...", ...]}), was added by dash-cli. A command that is not a
// non-empty array of strings is not.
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

// Uninstall removes dash-cli's dash-api MCP server and then the dash-docs skill
// (unless a.NoSkill is set: nothing is removed) from a found agent. The steps
// are independent: an MCP failure still removes the skill. An agent that was
// not found fails both steps without running, reading or removing anything.
// A step whose context is already done fails with an error wrapping
// ctx.Err() and does nothing.
//
// Claude Code's server is removed with "claude mcp remove -s user"; opencode
// has no remove command, so its global config files are edited in place,
// keeping comments and everything else; Claude Desktop's config file (a.Path)
// is edited the same way. Only entries dash-cli added (see ours) are
// removed. a.NoMCP is ignored.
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

// removeServer removes dash-cli's dash-api MCP server from the agent and
// reports whether anything was removed and which config files kept a dash-api
// entry dash-cli did not add.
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
// .claude.json exists, parses and has no top-level mcpServers["dash-api"],
// and no legacy .config.json (which Claude may read instead) exists. When
// .claude.json parses and its dash-api entry was not added by dash-cli,
// nothing is run, whatever the legacy file holds, and .claude.json is
// reported as foreign: "claude mcp remove" would delete that entry. The
// files are only read; Claude's own CLI edits them. A failed remove with no
// .claude.json at all means there was nothing to remove, unless it timed out
// or was canceled.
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

// claudeJSONPath returns Claude Code's user config file: .claude.json in
// $CLAUDE_CONFIG_DIR when it is set (it must be absolute), else in the home
// directory (not in ~/.claude).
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

// claudeServer reports which user-scope dash-api server the .claude.json
// content b holds. A b that can't be parsed counts as claudeOurs, so it
// keeps being removed with Claude's CLI. The "mcpServers" key is matched
// exactly, like the entry's own keys (see object).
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

// removeOpencodeServers removes dash-cli's dash-api entries from each of
// opencode's global config files that exists. It reports whether any file
// changed and the files that kept a foreign dash-api entry; the errors of
// files that could not be cleaned are joined, each naming its file.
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

// removeJSONEntry removes every dash-api member that isOurs accepts from the
// object at JSON pointer serversPtr in the JSONC file at path. It reports
// whether it removed any and whether a dash-api member isOurs rejects was
// kept; kept members stay byte-for-byte, as do comments and everything else.
// A missing, empty or entry-less file is left untouched, as is a file that
// fails to parse or whose dash-api members are all foreign. A file with more
// than maxDuplicates dash-api members is refused unchanged. Errors name
// handKey, the dotted key to remove by hand, where that is the way out.
//
// isOurs gets each member's value as standard JSON.
//
// strict applies Claude Desktop's rules: the file must be plain JSON passing
// checkDesktopConfig, the result must be valid JSON, and the file is only
// replaced when it still holds the bytes that were read.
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

// renameOurs gives each dash-api member of the object servers that isOurs
// accepts a fresh name, used by no other member, and returns those names in
// order; foreign is whether any dash-api member was rejected. A JSON pointer
// (and so a hujson patch) only reaches the first member of a name: renaming
// lets each of dash-cli's members be removed on its own, leaving foreign ones
// untouched. A value that fails to standardize counts as foreign.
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

// freshName returns a member name not in used and safe in a JSON pointer
// without escaping.
func freshName(used map[string]bool) string {
	for i := 0; ; i++ {
		if name := fmt.Sprintf("%s-remove-%d", ServerName, i); !used[name] {
			return name
		}
	}
}

// replaceFile atomically replaces the file at path, or the file it links to,
// with data: it writes a temporary file next to the target, syncs it, gives
// it the target's permissions and owner and renames it over the target. A
// symlink at path stays a symlink. A target the user made read-only is
// refused, since a rename would replace it anyway. On failure the target is
// unchanged and the temporary file is removed.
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
// dash-docs directory goes too when it is a real directory (not a symlink)
// left empty; a directory still holding other files is kept, and errors from
// that cleanup are ignored.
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
