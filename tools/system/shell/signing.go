package shell

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// signingAgent signs git objects only. The rest of the protocol reaches just the
// in-memory keyring of one command, and no request returns a private key.
type signingAgent struct{ agent.ExtendedAgent }

func (a signingAgent) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	// ssh-keygen starts every blob it signs for git this way; an SSH login never does.
	if !bytes.HasPrefix(data, []byte("SSHSIG\x00\x00\x00\x03git")) {
		return nil, errors.New("this agent only signs git objects")
	}
	return a.ExtendedAgent.SignWithFlags(key, data, flags)
}

// startSigning serves the stored key for a line that can sign, from a private
// directory with the agent's socket and the public key. It returns no directory
// when there is no usable key: the line then runs without one, see SigningHint.
func startSigning(plan preparedShellCommand) (dir string, stop func()) {
	home := config.InvokrHomeDir()
	identity, err := config.LoadGitIdentity(home)
	if err != nil || identity.SigningKey == "" || !slices.Contains(plan.commands, "git") || plan.readOnlyGit() || plan.tier == shellTierReadonly {
		return "", nil
	}
	pem, _ := os.ReadFile(config.GitIdentityKeyPath(home))
	key, err := ssh.ParseRawPrivateKey(pem)
	if err != nil {
		return "", nil
	}
	keyring := agent.NewKeyring().(agent.ExtendedAgent)
	if keyring.Add(agent.AddedKey{PrivateKey: key}) != nil {
		return "", nil
	}
	public, _ := keyring.List()
	// Not $TMPDIR: a socket path is limited to 108 bytes.
	if dir, err = os.MkdirTemp("/tmp", "invokr-sign-"); err != nil {
		return "", nil
	}
	var listener net.Listener
	if err = os.WriteFile(filepath.Join(dir, "key.pub"), []byte(public[0].String()), 0o600); err == nil {
		listener, err = net.Listen("unix", filepath.Join(dir, "agent"))
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil
	}
	go func() {
		for conn, err := listener.Accept(); err == nil; conn, err = listener.Accept() {
			go func() {
				defer func() { _ = conn.Close() }()
				_ = agent.ServeAgent(signingAgent{keyring}, conn)
			}()
		}
	}()
	return dir, func() {
		_, _ = listener.Close(), os.RemoveAll(dir)
		// The mount leaves its empty mountpoint in the shared scratch.
		_ = os.Remove(filepath.Join(sharedTmpDir(plan.workspaceRoot), filepath.Base(dir)))
	}
}

// withSigning points git at the agent in dir and stops it after the command.
func withSigning(spec core.ProcessSpec, dir string, stop func()) core.ProcessSpec {
	for i, kv := range spec.Env {
		if name, ok := strings.CutSuffix(kv, "="+config.GitIdentityKeyPath(config.InvokrHomeDir())); ok {
			spec.Env[i] = name + "=" + filepath.Join(dir, "key.pub")
		}
	}
	spec.Env = append(spec.Env, "SSH_AUTH_SOCK="+filepath.Join(dir, "agent"))
	build := spec.Build
	spec.Build = func(ctx context.Context) (*exec.Cmd, func() error, error) {
		cmd, cleanup, err := build(ctx)
		if err != nil {
			stop()
			return nil, nil, err
		}
		return cmd, func() error { defer stop(); return cleanup() }, nil
	}
	return spec
}

// SigningHint explains git's error about a signing key the sandbox did not get.
func SigningHint(stderr string) string {
	if !strings.Contains(stderr, "key "+config.GitIdentityKeyPath(config.InvokrHomeDir())) {
		return ""
	}
	return "invokr could not load its git signing key: it is missing, unreadable or needs a passphrase. The user can set it again with `invokr setup git-identity`."
}

// GitConfigHint explains git's error about a config file the sandbox locks.
func GitConfigHint(stderr string) string {
	if !strings.Contains(stderr, "config") || !strings.Contains(stderr, "Device or resource busy") {
		return ""
	}
	return "invokr locks the git config here, because its settings can make git run programs. The user can make this change, or allow it in Manual mode (shift+tab)."
}
