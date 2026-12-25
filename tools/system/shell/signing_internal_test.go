package shell

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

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

// git signs inside the sandbox only if it can read the key user.signingkey names;
// the home holding it also holds the gh login, so only the key file is mounted.
func TestSandboxMountsOnlyTheSigningKey(t *testing.T) {
	home, ws := t.TempDir(), t.TempDir()
	key := config.GitIdentityKeyPath(home)
	if err := os.WriteFile(key, []byte("key material"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	if err := fsutil.SaveJSON(config.GitIdentityPath(home),
		config.GitIdentityConfig{Name: "octocat-bot", Email: "octocat-bot@example.com", SigningKey: config.GitIdentityKeyFileName}); err != nil {
		t.Fatalf("save identity: %v", err)
	}
	t.Setenv("INVOKR_HOME", home)
	plan := preparedShellCommand{workspaceRoot: ws, cwd: ws, mode: approval.Manual,
		commands: []string{"git"}, line: "git commit -m x"}
	sb := sandboxPlan("/bin/bash", plan)
	if !slices.Contains(sb.RO, key) {
		t.Fatalf("%s is not mounted read-only: %v", key, sb.RO)
	}
	for _, mounted := range slices.Concat(sb.RO, sb.RW, sb.Sealed, sb.PinnedRO) {
		for _, broad := range []string{home, config.GitIdentityDir(home), config.GitIdentityPath(home)} {
			if mounted == broad {
				t.Fatalf("%s exposes more of the Invokr home than the key", mounted)
			}
		}
	}
}

// An identity that does not sign adds no key mount: the sandbox stays as it was.
func TestSandboxMountsNoKeyWithoutSigning(t *testing.T) {
	home, ws := t.TempDir(), t.TempDir()
	if err := fsutil.SaveJSON(config.GitIdentityPath(home),
		config.GitIdentityConfig{Name: "octocat-bot", Email: "octocat-bot@example.com"}); err != nil {
		t.Fatalf("save identity: %v", err)
	}
	t.Setenv("INVOKR_HOME", home)
	plan := preparedShellCommand{workspaceRoot: ws, cwd: ws, mode: approval.Manual,
		commands: []string{"git"}, line: "git commit -m x"}
	sb := sandboxPlan("/bin/bash", plan)
	if slices.Contains(sb.RO, config.GitIdentityKeyPath(home)) {
		t.Fatalf("an identity with no signing key mounted the key file: %v", sb.RO)
	}
}
