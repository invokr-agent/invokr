package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/support/fsutil"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/core/sandbox"
)

// signingRepo is a repository with one signed commit and tag, made on the host
// by a throwaway identity in a temporary Invokr home.
func signingRepo(t *testing.T) (home, repo string) {
	t.Helper()
	if !sandbox.Available() {
		t.Skip("namespace sandboxing is unavailable")
	}
	home, repo = t.TempDir(), t.TempDir()
	key := config.GitIdentityKeyPath(home)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Skipf("ssh-keygen: %v: %s", err, out)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repo+"/signers", []byte("octocat-bot@example.com "+string(pub)), 0o600); err != nil {
		t.Fatal(err)
	}
	identity := config.GitIdentityConfig{Name: "octocat-bot", Email: "octocat-bot@example.com", SigningKey: config.GitIdentityKeyFileName}
	if err := fsutil.SaveJSON(config.GitIdentityPath(home), identity); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INVOKR_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	for _, kv := range config.GitIdentityEnv(identity, home) {
		name, value, _ := strings.Cut(kv, "=")
		t.Setenv(name, value)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "gpg.ssh.allowedSignersFile", repo + "/signers"},
		{"commit", "-q", "--allow-empty", "-m", "first"}, {"tag", "-s", "-m", "one", "v1"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return home, repo
}

func runSigningLine(t *testing.T, repo, line string, tier shellTier, mode approval.Mode) core.RunResult {
	t.Helper()
	spec, err := processSpec(preparedShellCommand{workspaceRoot: repo, cwd: repo, roots: []string{repo}, mode: mode,
		commands: []string{"git", "cat"}, line: line, tier: tier, isolateEnv: true, foreground: true})
	if err != nil {
		t.Fatal(err)
	}
	spec.OutputLimit = 1 << 16
	res, _ := core.RunProcess(t.Context(), spec)
	return res
}

func TestSandboxReadOnlyGitLines(t *testing.T) {
	home, repo := signingRepo(t)
	for _, mode := range []approval.Mode{approval.Manual, approval.Plan} {
		if res := runSigningLine(t, repo, "git status; cat "+config.GitIdentityKeyPath(home), shellTierReadonly, mode); !strings.Contains(res.Stderr, "No such file") || strings.Contains(res.Stdout, "PRIVATE KEY") {
			t.Fatalf("%v: key file is visible, stderr %q", mode, res.Stderr)
		}
		for _, line := range []string{"git log --show-signature", "git tag -v v1"} {
			if res := runSigningLine(t, repo, line, shellTierReadonly, mode); res.ExitCode != 0 || !strings.Contains(res.Stdout+res.Stderr, "Good \"git\" signature") {
				t.Fatalf("%v %s: %+v", mode, line, res)
			}
		}
	}
}

func TestSandboxSignsCommits(t *testing.T) {
	_, repo := signingRepo(t)
	res := runSigningLine(t, repo, "git commit -q --allow-empty -m second && git log -1 --show-signature", shellTierWrite, approval.Manual)
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "Good \"git\" signature") || !strings.Contains(res.Stdout, "second") {
		t.Fatalf("%+v", res)
	}
}

// The sandbox sees the agent's directory, which is gone after the command, and
// nothing of the Invokr home.
func TestSandboxSigningAgent(t *testing.T) {
	home, repo := signingRepo(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp) // the shared scratch is below it
	line := "cat " + config.GitIdentityKeyPath(home) + "; ls " + home + `; cd "$(dirname "$SSH_AUTH_SOCK")" && echo * && ssh-add -L && cat key.pub; echo x >/tmp/x
ssh-keygen -q -Y sign -n git -f key.pub - </tmp/x; ssh-keygen -q -Y sign -n file -f key.pub - </tmp/x`
	res := runSigningLine(t, repo, line, shellTierWrite, approval.Manual)
	if strings.Contains(res.Stdout, "PRIVATE KEY") || strings.Count(res.Stdout, "BEGIN SSH SIGNATURE") != 1 ||
		!strings.HasPrefix(res.Stdout, "agent key.pub\n") || strings.Count(res.Stdout, "ssh-ed25519 ") != 2 {
		t.Fatalf("%+v", res)
	}
	spec, err := processSpec(preparedShellCommand{workspaceRoot: repo, cwd: repo, roots: []string{repo}, commands: []string{"git", "sleep"},
		line: "sleep 60", tier: shellTierWrite, isolateEnv: true, foreground: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, _ = core.RunProcess(ctx, spec)
	socket := strings.TrimPrefix(spec.Env[len(spec.Env)-1], "SSH_AUTH_SOCK=")
	if _, err := os.Stat(filepath.Dir(socket)); !os.IsNotExist(err) || !filepath.IsAbs(socket) {
		t.Fatalf("%s is left behind: %v", socket, err)
	}
	if left, _ := filepath.Glob(sharedTmpDir(repo) + "/invokr-sign-*"); len(left) != 0 {
		t.Fatalf("left in the shared scratch: %v", left)
	}
}

// Without a usable key only signing fails, with a hint; the key is not mounted.
func TestSandboxWithoutUsableKey(t *testing.T) {
	home, repo := signingRepo(t)
	key := config.GitIdentityKeyPath(home)
	for _, name := range []string{"passphrase", "unreadable", "missing"} {
		err := map[string]func() error{
			"passphrase": exec.Command("ssh-keygen", "-q", "-p", "-N", "secret", "-f", key).Run,
			"unreadable": func() error { return os.Chmod(key, 0) },
			"missing":    func() error { return os.Remove(key) },
		}[name]()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res := runSigningLine(t, repo, "git add -A && git checkout -q -B other", shellTierWrite, approval.Manual); res.ExitCode != 0 {
			t.Fatalf("%s: %+v", name, res)
		}
		res := runSigningLine(t, repo, "cat "+key+"; git commit --allow-empty -m x", shellTierWrite, approval.Manual)
		if res.ExitCode == 0 || strings.Contains(res.Stdout, "PRIVATE KEY") || SigningHint(res.Stderr) == "" {
			t.Fatalf("%s: %+v", name, res)
		}
	}
}

// An identity that does not sign gets no agent: the sandbox stays as it was.
func TestSandboxWithoutSigningKey(t *testing.T) {
	home, _ := signingRepo(t)
	if err := fsutil.SaveJSON(config.GitIdentityPath(home),
		config.GitIdentityConfig{Name: "octocat-bot", Email: "octocat-bot@example.com"}); err != nil {
		t.Fatalf("save identity: %v", err)
	}
	if dir, _ := startSigning(preparedShellCommand{commands: []string{"git"}, tier: shellTierWrite}); dir != "" {
		t.Fatalf("got an agent in %s", dir)
	}
}
