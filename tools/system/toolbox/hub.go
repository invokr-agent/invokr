package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/invokr-agent/invokr/capability/skills/hub"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/support/fsutil"

	"github.com/gofrs/flock"
)

// HubRepo is the repository `invokr toolbox install` and the /tools Install tab read from.
const HubRepo = "invokr-agent/toolbox"

// HubApprovals are the policy.approval values offered at install time.
var HubApprovals = []string{"always_ask", "ask_once", "ask", "auto"}

// HubTool is one installable tools/<name> directory in the hub clone.
type HubTool struct {
	Name, Description, Approval, Dir string
	Installed                        bool
}

// HubTools pulls the hub clone (reusing the skills hub cache) and lists its tools.
func HubTools(ctx context.Context, app config.AppConfig) ([]HubTool, error) {
	app = app.WithDefaults()
	repo, err := hub.NewService(app).Refresh(ctx, HubRepo)
	if err != nil {
		return nil, err
	}
	manifests, _ := filepath.Glob(filepath.Join(repo, "tools", "*", "plugin.json"))
	var found []HubTool
	for _, manifest := range manifests {
		var spec toolboxSpec
		if raw, err := os.ReadFile(manifest); err != nil || json.Unmarshal(raw, &spec) != nil {
			continue
		}
		name := filepath.Base(filepath.Dir(manifest))
		_, missing := os.Stat(filepath.Join(app.Toolbox.Dir, name))
		found = append(found, HubTool{Name: name, Description: spec.Description, Approval: spec.Policy.Approval, Dir: filepath.Dir(manifest), Installed: missing == nil})
	}
	return found, nil
}

// hubSourceFile records, inside an installed tool, the repository it came from.
const hubSourceFile = ".source"

// InstallHubTool stages tool next to the toolbox dir's older copy, writes approval into its manifest and swaps it in.
// The older copy's secrets carry over; the notice names hosts it allowed that the new manifest does not.
func InstallHubTool(app config.AppConfig, tool HubTool, approval string) (string, error) {
	root := app.WithDefaults().Toolbox.Dir
	dst := filepath.Join(root, tool.Name)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(root, "."+tool.Name+"-staging-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	if err := os.CopyFS(staging, os.DirFS(tool.Dir)); err != nil {
		return "", err
	}
	if err := setApproval(filepath.Join(staging, "plugin.json"), approval); err != nil {
		return "", err
	}
	unlock, err := LockToolDirs(root)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := restoreBackup(dst); err != nil {
		return "", err
	}
	if err := keepSecrets(dst, staging); err != nil {
		return "", err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(staging, hubSourceFile), []byte(HubRepo), 0o600); err != nil {
		return "", err
	}
	shipped := manifestHosts(staging)
	reset := slices.DeleteFunc(manifestHosts(dst), func(host string) bool { return slices.Contains(shipped, host) })
	leftovers, err := ReplaceToolDir(staging, dst)
	if err != nil {
		return "", err
	}
	var notice string
	if len(reset) > 0 {
		notice = fmt.Sprintf("; no longer allows %q: if you set that host, edit the tool's files again", reset)
	}
	if leftovers != "" {
		notice += "; " + leftovers
	}
	return notice, nil
}

func setApproval(path, approval string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	policy, ok := spec["policy"].(map[string]any)
	if !ok {
		return fmt.Errorf("%s: missing policy", path)
	}
	policy["approval"] = approval
	out, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}

// keepSecrets copies the secrets of the tool in old to staging, and refuses when old is not known to come from HubRepo:
// another author's tool of the same name must not receive them.
func keepSecrets(old, staging string) error {
	path := filepath.Join(old, secretsFile)
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if from, _ := os.ReadFile(filepath.Join(old, hubSourceFile)); string(from) != HubRepo {
		return fmt.Errorf("not installed: the current tool is not recorded as coming from %s, so its secrets are not passed on; move %s out of the tool's folder, install again, then move it back if you trust the new tool", HubRepo, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(staging, secretsFile), data, info.Mode().Perm())
}

func manifestHosts(dir string) []string {
	spec, _, _ := fsutil.ReadJSON[toolboxSpec](filepath.Join(dir, "plugin.json"))
	return spec.Network.AllowHosts
}

// LockToolDirs serialises swaps in the toolbox dir root, across processes too.
func LockToolDirs(root string) (func(), error) {
	lock := flock.New(filepath.Join(root, ".install.lock"))
	if err := lock.Lock(); err != nil {
		return nil, fmt.Errorf("lock toolbox dir: %w", err)
	}
	return func() { _ = lock.Unlock() }, nil
}

// restoreBackup puts back the only copy of toolDir that a crash inside ReplaceToolDir left behind.
func restoreBackup(toolDir string) error {
	if _, err := os.Lstat(toolDir); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	backups, err := toolBackups(toolDir)
	if err != nil || len(backups) != 1 {
		return err
	}
	return os.Rename(backups[0], toolDir)
}

// toolBackups lists the copies of toolDir that ReplaceToolDir left behind.
func toolBackups(toolDir string) ([]string, error) {
	root, name := filepath.Split(toolDir)
	backups, err := fs.Glob(os.DirFS(root), "."+name+"-staging-*-backup")
	for i, dir := range backups {
		backups[i] = filepath.Join(root, dir)
	}
	return backups, err
}

// ReplaceToolDir renames stagingDir to toolDir, restoring the previous tool if that fails.
// Callers hold LockToolDirs. The notice names old copies still on disk. They are never deleted here, as one may hold
// the only copy of the tool's secrets.
func ReplaceToolDir(stagingDir, toolDir string) (notice string, err error) {
	backupDir := stagingDir + "-backup"
	if err := os.Rename(toolDir, backupDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("backup existing tool: %w", err)
	}
	if err := os.Rename(stagingDir, toolDir); err != nil {
		err = fmt.Errorf("install staged tool: %w", err)
		if rollbackErr := os.Rename(backupDir, toolDir); rollbackErr != nil && !errors.Is(rollbackErr, os.ErrNotExist) {
			return "", fmt.Errorf("%w; restore previous tool: %v", err, rollbackErr)
		}
		return "", err
	}
	_ = os.RemoveAll(backupDir) // named below if it is still there
	if backups, _ := toolBackups(toolDir); len(backups) > 0 {
		return "old copies remain, check them for saved secrets before you delete them: " + strings.Join(backups, ", "), nil
	}
	return "", nil
}
