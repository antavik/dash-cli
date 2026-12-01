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

// opencodeServerPtr is the JSON pointer of dash-cli's entry in an opencode
// config (opencode v2 shape; install never writes the v1 "mcp.<name>" shape).
const opencodeServerPtr = "/mcp/servers/" + ServerName

// maxDuplicates bounds how many same-named dash-api entries are removed from
// one opencode config (JSONC allows duplicate keys).
const maxDuplicates = 10

// UninstallResult is the outcome of uninstalling from one agent. A step with
// nothing to remove has its Removed field false and its error nil. MCPRemoved
// and MCPErr may both be set when only some opencode config files were cleaned.
type UninstallResult struct {
	Agent        Agent
	MCPRemoved   bool
	MCPErr       error
	SkillPath    string // SKILL.md path looked at (set whenever it could be computed)
	SkillRemoved bool
	SkillErr     error
}

// Failed reports whether either step failed.
func (r UninstallResult) Failed() bool {
	return r.MCPErr != nil || r.SkillErr != nil
}

// Uninstall removes the dash-api MCP server and then the dash-docs skill from
// a found agent. The steps are independent: an MCP failure still removes the
// skill. An agent that was not found fails both steps without running,
// reading or removing anything. A step whose context is already done fails
// with an error wrapping ctx.Err() and does nothing.
//
// Claude Code's server is removed with "claude mcp remove -s user"; opencode
// has no remove command, so its global config files are edited in place,
// keeping comments and everything else. a.NoMCP is ignored.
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
		res.MCPRemoved, res.MCPErr = removeServer(ctx, env, a)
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

// removeServer removes the dash-api MCP server from the agent and reports
// whether anything was removed.
func removeServer(ctx context.Context, env Env, a Agent) (bool, error) {
	switch a.ID {
	case claudeID:
		return removeClaudeServer(ctx, env, a.Path)
	case opencodeID:
		return removeOpencodeServers(env)
	default:
		return false, fmt.Errorf("unknown agent %q", a.ID)
	}
}

// removeClaudeServer runs "claude mcp remove -s user dash-api" unless
// .claude.json exists, parses and has no top-level mcpServers["dash-api"],
// and no legacy .config.json (which Claude may read instead) exists. The
// files are only read; Claude's own CLI edits them. A failed remove with no
// .claude.json at all means there was nothing to remove, unless it timed out
// or was canceled.
func removeClaudeServer(ctx context.Context, env Env, path string) (bool, error) {
	cfg, err := claudeJSONPath(env)
	if err != nil {
		return false, err
	}
	dir, err := claudeConfigDir(env)
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(cfg) //nolint:gosec // G304: cfg is Claude's config file, from $CLAUDE_CONFIG_DIR or the home directory; it is only read
	missing := errors.Is(err, fs.ErrNotExist)
	_, legacyErr := os.Stat(filepath.Join(dir, ".config.json"))
	if err == nil && !claudeHasServer(b) && legacyErr != nil {
		return false, nil
	}

	if _, err := env.Run(ctx, path, "mcp", "remove", "-s", "user", ServerName); err != nil {
		stopped := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
		if missing && !stopped {
			return false, nil
		}
		return false, err
	}
	return true, nil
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

// claudeHasServer reports whether the .claude.json content b may hold a
// user-scope dash-api server: true when it does or when b can't be parsed.
func claudeHasServer(b []byte) bool {
	var cfg struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return true
	}
	_, ok := cfg.MCPServers[ServerName]
	return ok
}

// removeOpencodeServers removes the dash-api entry from each of opencode's
// global config files that exists. It reports whether any file changed; the
// errors of files that could not be cleaned are joined, each naming its file.
func removeOpencodeServers(env Env) (bool, error) {
	dir := opencodeConfigDir(env)
	var removed bool
	var errs []error
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		ok, err := removeOpencodeServer(filepath.Join(dir, name))
		removed = removed || ok
		if err != nil {
			errs = append(errs, err)
		}
	}
	return removed, errors.Join(errs...)
}

// removeOpencodeServer removes every mcp.servers["dash-api"] entry from the
// JSONC file at path and reports whether it did. A missing, empty or
// entry-less file is left untouched, as is a file that fails to parse.
func removeOpencodeServer(path string) (bool, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: path is opencode's global config file, from $XDG_CONFIG_HOME or the home directory
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return false, nil
	}

	v, err := hujson.Parse(b)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	patch := fmt.Appendf(nil, `[{"op":"remove","path":%q}]`, opencodeServerPtr)
	n := 0
	for ; n < maxDuplicates && v.Find(opencodeServerPtr) != nil; n++ {
		if err := v.Patch(patch); err != nil {
			return false, fmt.Errorf("%s: %w", path, err)
		}
	}
	if n == 0 {
		return false, nil
	}

	if err := replaceFile(path, v.Pack()); err != nil {
		return false, fmt.Errorf("%s: %w; remove %q by hand", path, err, "mcp.servers."+ServerName)
	}
	return true, nil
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
