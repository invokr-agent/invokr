package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/invokr-agent/invokr/constants"
	"github.com/invokr-agent/invokr/support/fsutil"
)

// ToolboxDirInUse is the toolbox directory this process loads tools from.
var ToolboxDirInUse atomic.Value

var globEscape = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

// SecretsBelow names, relative to root, the files below it that hold invokr's
// keys and logins: the signing key, the gh login, config.json and its copies
// (api_key), and tool tokens.
func SecretsBelow(root string) []string {
	home := globEscape.Replace(InvokrHomeDir())
	toolbox, _ := ToolboxDirInUse.Load().(string)
	toolbox = globEscape.Replace(toolbox)
	source, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	var below []string
	for _, pattern := range []string{
		GitIdentityKeyPath(home), filepath.Join(GitIdentityDir(home), "*"),
		filepath.Join(home, constants.DefaultConfigFile+"*"), filepath.Join(home, "*", constants.DefaultConfigFile+"*"),
		filepath.Join(home, constants.DefaultToolboxDir, "*", constants.ToolSecretsFile+"*"), filepath.Join(toolbox, "*", constants.ToolSecretsFile+"*"),
	} {
		found, _ := filepath.Glob(pattern)
		for _, path := range found {
			path, _ = filepath.EvalSymlinks(path)
			info, err := os.Stat(path)
			if rel, inside := fsutil.RelInside(source, path); inside && err == nil && info.Mode().IsRegular() {
				below = append(below, rel)
			}
		}
	}
	return below
}
