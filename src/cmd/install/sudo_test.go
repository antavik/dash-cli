package install

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/antavik/dash-cli/src/cmd"
)

// install and uninstall refuse to run as root on behalf of a user (sudo, or
// su keeping the user's HOME): they would write root-owned files into the
// user's home and follow its symlinks as root. A root container (euid 0, no
// SUDO_UID, HOME owned by root) keeps working. The geteuid and homeOwner
// seams fake the process identity; SUDO_UID comes from inst.Env.Getenv.

// asIdentity sets the geteuid and homeOwner seams for the test: the process
// runs with euid, and the home directory is owned by owner (or homeOwner
// fails with ownerErr). It returns a pointer to the homes homeOwner was
// asked about.
func asIdentity(t *testing.T, euid, owner int, ownerErr error) *[]string {
	t.Helper()
	oldEuid, oldOwner := geteuid, homeOwner
	t.Cleanup(func() { geteuid, homeOwner = oldEuid, oldOwner })
	var asked []string
	geteuid = func() int { return euid }
	homeOwner = func(home string) (int, error) {
		asked = append(asked, home)
		return owner, ownerErr
	}
	return &asked
}

// commands runs each of install and uninstall with -y against f.
var commands = []struct {
	name string
	use  func(t *testing.T, f *fake)
	run  func(t *testing.T, f *fake) (string, error)
}{
	{
		name: "install",
		use:  use,
		run: func(t *testing.T, _ *fake) (string, error) {
			return runInstall(t, []string{"-y"}, validConfig(), failReader{t})
		},
	},
	{
		name: "uninstall",
		use:  useUninstall,
		run: func(t *testing.T, _ *fake) (string, error) {
			return runUninstall(t, []string{"-y"}, validConfig(), failReader{t})
		},
	},
}

// assertUntouched checks nothing was detected, run, written or removed.
func assertUntouched(t *testing.T, f *fake) {
	t.Helper()
	f.mu.Lock()
	runs, lookups := len(f.runs), len(f.lookups)
	f.mu.Unlock()
	if runs != 0 || lookups != 0 {
		t.Errorf("detected agents (%d runs, %d PATH lookups), want nothing", runs, lookups)
	}
	if got := readFile(t, f.claudeJSON()); got != claudeWithServer {
		t.Errorf(".claude.json changed: %s", got)
	}
	if got := readFile(t, f.opencodeJSON()); got != opencodeWithServer {
		t.Errorf("opencode.json changed: %s", got)
	}
	if got := readFile(t, f.claudeSkill()); got != "skill" {
		t.Errorf("Claude Code skill at %s was rewritten (%d bytes)", f.claudeSkill(), len(got))
	}
	if got := readFile(t, f.opencodeSkill()); got != "skill" {
		t.Errorf("opencode skill at %s was rewritten (%d bytes)", f.opencodeSkill(), len(got))
	}
}

func TestRefuseSudo(t *testing.T) {
	tests := []struct {
		name    string
		sudoUID string
		owner   int
	}{
		// sudo -H: HOME is root's, but SUDO_UID gives the invoking user away.
		{name: "SUDO_UID set, home owned by root", sudoUID: "501", owner: 0},
		{name: "SUDO_UID set, home owned by the user", sudoUID: "501", owner: 501},
		// su, or sudo without SUDO_UID: root working in a user's home.
		{name: "no SUDO_UID, home owned by a user", owner: 501},
	}
	for _, c := range commands {
		for _, tt := range tests {
			t.Run(c.name+"/"+tt.name, func(t *testing.T) {
				f := newFake(t, "claude", "opencode")
				seedClaude(t, f)
				seedOpencode(t, f)
				if tt.sudoUID != "" {
					f.vars = map[string]string{"SUDO_UID": tt.sudoUID}
				}
				c.use(t, f)
				asked := asIdentity(t, 0, tt.owner, nil)

				out, err := c.run(t, f)

				if !errors.Is(err, cmd.ErrUsage) {
					t.Errorf("%s as root error = %v, want a usage error (exit 2)", c.name, err)
				}
				if err == nil || !strings.Contains(err.Error(), "do not run with sudo") {
					t.Errorf("%s as root error = %v, want it to say \"do not run with sudo\"", c.name, err)
				}
				if out != "" {
					t.Errorf("stdout = %q, want nothing", out)
				}
				assertUntouched(t, f)
				if tt.sudoUID == "" && (len(*asked) != 1 || (*asked)[0] != f.home) {
					t.Errorf("homeOwner asked about %q, want [%q] (the Env's home)", *asked, f.home)
				}
			})
		}
	}
}

// A root container: euid 0, no SUDO_UID and a home owned by root.
func TestRootContainerAllowed(t *testing.T) {
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			seedClaude(t, f)
			seedOpencode(t, f)
			c.use(t, f)
			asked := asIdentity(t, 0, 0, nil)

			out, err := c.run(t, f)

			if err != nil {
				t.Fatalf("%s as root in a container error = %v, want nil\nstdout:\n%s", c.name, err, out)
			}
			if !strings.Contains(out, restartFooter) {
				t.Errorf("stdout lacks %q\nstdout:\n%s", restartFooter, out)
			}
			if len(*asked) != 1 || (*asked)[0] != f.home {
				t.Errorf("homeOwner asked about %q, want [%q] (the Env's home)", *asked, f.home)
			}
			if c.name == "install" && len(f.mcpAdds("claude")) != 1 {
				t.Errorf("claude adds = %q, want one", f.mcpAdds("claude"))
			}
			if c.name == "uninstall" && len(f.mcpRemoves("claude")) != 1 {
				t.Errorf("claude removes = %q, want one", f.mcpRemoves("claude"))
			}
		})
	}
}

// A non-root user is never refused, even with SUDO_UID inherited from a
// parent sudo session, and their home's owner is not looked up.
func TestNonRootAllowed(t *testing.T) {
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			seedClaude(t, f)
			seedOpencode(t, f)
			f.vars = map[string]string{"SUDO_UID": "501"}
			c.use(t, f)
			asked := asIdentity(t, 501, 0, errors.New("homeOwner must not decide for a non-root user"))

			out, err := c.run(t, f)

			if err != nil {
				t.Fatalf("%s as a user error = %v, want nil\nstdout:\n%s", c.name, err, out)
			}
			if len(*asked) != 0 {
				t.Errorf("homeOwner asked about %q, want it never called for a non-root user", *asked)
			}
		})
	}
}

// As root with no SUDO_UID, an unknown home owner is not proof of a root
// container: fail before detecting anything.
func TestRootHomeOwnerUnknown(t *testing.T) {
	errStat := errors.New("stat home: permission denied")
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "claude", "opencode")
			seedClaude(t, f)
			seedOpencode(t, f)
			c.use(t, f)
			asIdentity(t, 0, 0, errStat)

			out, err := c.run(t, f)

			if !errors.Is(err, errStat) {
				t.Errorf("%s error = %v, want it to wrap %v", c.name, err, errStat)
			}
			if out != "" {
				t.Errorf("stdout = %q, want nothing", out)
			}
			assertUntouched(t, f)
		})
	}
}

// The default homeOwner reports the uid owning the directory.
func TestHomeOwnerDefault(t *testing.T) {
	dir := t.TempDir()
	uid, err := homeOwner(dir)
	if err != nil {
		t.Fatalf("homeOwner(%q) error = %v", dir, err)
	}
	if want := os.Getuid(); uid != want {
		t.Errorf("homeOwner(%q) = %d, want %d (the test's uid, which created it)", dir, uid, want)
	}
	if _, err := homeOwner(dir + "/missing"); err == nil {
		t.Error("homeOwner(missing dir) error = nil, want one")
	}
}
