package toolbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
)

func TestInstallHubToolCopiesAndSetsApproval(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(`{"name":"x","policy":{"tiers":["t"],"approval":"always_ask"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	app := config.AppConfig{Toolbox: config.ToolboxConfig{Dir: dst}}
	if _, err := InstallHubTool(app, HubTool{Name: "x", Dir: src}, "auto"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dst, "x", "plugin.json"))
	if err != nil || !strings.Contains(string(raw), `"approval": "auto"`) {
		t.Fatalf("manifest not rewritten: %s %v", raw, err)
	}
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

const hubManifest = `{"name":"x","policy":{"approval":"ask"},"network":{"allow_hosts":["%s"]}}`

// installedHubTool returns a config, a hub tool installed under it, and the tool's live directory.
func installedHubTool(t *testing.T) (config.AppConfig, HubTool, string) {
	t.Helper()
	app := config.AppConfig{Toolbox: config.ToolboxConfig{Dir: t.TempDir()}}
	tool := HubTool{Name: "x", Dir: t.TempDir()}
	writeTree(t, tool.Dir, map[string]string{"plugin.json": fmt.Sprintf(hubManifest, "shipped.invalid"), "main.py": "v1"})
	if _, err := InstallHubTool(app, tool, "ask"); err != nil {
		t.Fatal(err)
	}
	return app, tool, filepath.Join(app.Toolbox.Dir, "x")
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
		t.Fatalf("%s = %q, %v; want %q", path, raw, err, want)
	}
}

func assertOnlyTool(t *testing.T, root string) {
	t.Helper()
	if dirs, err := filepath.Glob(filepath.Join(root, "*x*")); err != nil || len(dirs) != 1 {
		t.Fatalf("copies of the tool = %v, %v; want only x", dirs, err)
	}
}

func TestReinstallKeepsSecretsAndReportsResetHosts(t *testing.T) {
	app, tool, live := installedHubTool(t)
	secrets, err := WriteToolSecret(app.Toolbox.Dir, "x", "tok")
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, live, map[string]string{"plugin.json": fmt.Sprintf(hubManifest, "home.example.com")})
	writeTree(t, tool.Dir, map[string]string{"main.py": "v2"})

	notice, err := InstallHubTool(app, tool, "ask")
	if err != nil || !strings.Contains(notice, "home.example.com") {
		t.Fatalf("notice = %q, %v; want the reset host", notice, err)
	}
	assertFile(t, filepath.Join(live, "main.py"), "v2")
	assertFile(t, secrets, `{"token":"tok"}`)
	if info, err := os.Stat(secrets); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secrets mode = %v, %v; want 0600", info, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(live, "plugin.json")); strings.Contains(string(raw), "home.example.com") {
		t.Fatalf("old host merged into the new manifest: %s", raw)
	}
	// No copy outside the tool's folder, so removing the folder uninstalls the secrets too.
	assertOnlyTool(t, app.Toolbox.Dir)
}

func TestFailedReinstallKeepsOldTool(t *testing.T) {
	for name, breakHub := range map[string]func(HubTool) error{
		"copy":     func(tool HubTool) error { return os.RemoveAll(tool.Dir) },
		"manifest": func(tool HubTool) error { return os.WriteFile(filepath.Join(tool.Dir, "plugin.json"), nil, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			app, tool, live := installedHubTool(t)
			writeTree(t, live, map[string]string{".secrets.json": "old"})
			if err := breakHub(tool); err != nil {
				t.Fatal(err)
			}
			if _, err := InstallHubTool(app, tool, "ask"); err == nil {
				t.Fatal("broken install succeeded")
			}
			assertFile(t, filepath.Join(live, "main.py"), "v1")
			assertFile(t, filepath.Join(live, ".secrets.json"), "old")
			assertOnlyTool(t, app.Toolbox.Dir)
		})
	}
}

func TestInstallRefusesSecretsFromAnotherSource(t *testing.T) {
	for name, source := range map[string]string{"unrecorded": "", "other": "someone/else"} {
		t.Run(name, func(t *testing.T) {
			app, tool, live := installedHubTool(t)
			writeTree(t, live, map[string]string{".secrets.json": "old", hubSourceFile: source, "main.py": "theirs"})
			if _, err := InstallHubTool(app, tool, "ask"); err == nil || !strings.Contains(err.Error(), ".secrets.json") {
				t.Fatalf("err = %v, want a refusal naming the secrets file", err)
			}
			assertFile(t, filepath.Join(live, "main.py"), "theirs")
			assertFile(t, filepath.Join(live, ".secrets.json"), "old")
		})
	}
}

func TestInstallRestoresSecretsAfterCrashedSwap(t *testing.T) {
	app, tool, live := installedHubTool(t)
	writeTree(t, live, map[string]string{".secrets.json": "old"})
	if err := os.Rename(live, filepath.Join(app.Toolbox.Dir, ".x-staging-1-backup")); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallHubTool(app, tool, "ask"); err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(live, ".secrets.json"), "old")
	assertOnlyTool(t, app.Toolbox.Dir)
}

func TestReinstallNamesOlderCopiesAndKeepsThem(t *testing.T) {
	app, tool, live := installedHubTool(t)
	for _, state := range []string{"live", "missing"} {
		if state == "missing" {
			if err := os.RemoveAll(live); err != nil {
				t.Fatal(err)
			}
		}
		for dir, file := range map[string]string{".x-staging-1-backup": secretsFile, ".x-staging-2-backup": "main.py"} {
			dir = filepath.Join(app.Toolbox.Dir, dir)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			writeTree(t, dir, map[string]string{file: "old"})
		}
		notice, err := InstallHubTool(app, tool, "ask")
		if err != nil {
			t.Fatal(err)
		}
		for dir, file := range map[string]string{".x-staging-1-backup": secretsFile, ".x-staging-2-backup": "main.py"} {
			dir = filepath.Join(app.Toolbox.Dir, dir)
			if !strings.Contains(notice, dir) {
				t.Errorf("%s: notice = %q, want it to name %s", state, notice, dir)
			}
			assertFile(t, filepath.Join(dir, file), "old")
		}
	}
}

func TestInstallNamesOldCopyItCannotDelete(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	app, tool, live := installedHubTool(t)
	if err := os.Chmod(live, 0o500); err != nil {
		t.Fatal(err)
	}
	notice, err := InstallHubTool(app, tool, "ask")
	backups, _ := filepath.Glob(filepath.Join(app.Toolbox.Dir, ".x-staging-*-backup"))
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want one", backups)
	}
	t.Cleanup(func() { _ = os.Chmod(backups[0], 0o700) })
	if err != nil || !strings.Contains(notice, backups[0]) {
		t.Fatalf("notice = %q, %v; want it to name %s", notice, err, backups[0])
	}
}

func TestShippedSecretsAndSourceDoNotWin(t *testing.T) {
	app, tool, live := installedHubTool(t)
	writeTree(t, live, map[string]string{".secrets.json": "user"})
	writeTree(t, tool.Dir, map[string]string{".secrets.json": "shipped", hubSourceFile: "someone/else"})
	if _, err := InstallHubTool(app, tool, "ask"); err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(live, ".secrets.json"), "user")
	assertFile(t, filepath.Join(live, hubSourceFile), HubRepo)
}
