package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// qtPluginCategories mirrors the set linuxdeploy-plugin-qt deploys by
// default for a typical desktop app: the platform integration is mandatory,
// the rest cover the common toolkit features apps tend to hit at runtime.
// Categories that don't exist for a given Qt install are skipped.
var qtPluginCategories = []string{
	"platforms",
	"platforminputcontexts",
	"iconengines",
	"imageformats",
	"styles",
	"tls",
	"xcbglintegrations",
	"generic",
	"wayland-decoration-client",
	"wayland-graphics-integration-client",
	"wayland-shell-integration",
}

// detectQtMajorVersion looks for Qt's core library in a resolved dependency
// list, since Qt plugin discovery is version-specific (qmake vs qmake6).
func detectQtMajorVersion(deps []Dependency) (string, bool) {
	for _, dep := range deps {
		switch {
		case strings.HasPrefix(dep.Name, "libQt6Core.so"):
			return "6", true
		case strings.HasPrefix(dep.Name, "libQt5Core.so"):
			return "5", true
		}
	}
	return "", false
}

// qtPluginDir asks Qt's own qmake where its plugins live, the same query
// linuxdeploy-plugin-qt uses, rather than guessing distro-specific paths.
func qtPluginDir(majorVersion string) (string, error) {
	tool := "qmake6"
	if majorVersion == "5" {
		tool = "qmake"
	}
	out, err := exec.Command(tool, "-query", "QT_INSTALL_PLUGINS").Output()
	if err != nil {
		return "", fmt.Errorf("running %s -query QT_INSTALL_PLUGINS: %w", tool, err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", fmt.Errorf("%s -query QT_INSTALL_PLUGINS returned an empty path", tool)
	}
	return dir, nil
}

// BundleQtPlugins copies qtPluginCategories from pluginRoot into
// bundleLibDir/qt/plugins, then resolves and bundles each plugin's own
// shared library dependencies. Plugins are dlopen'd by Qt at runtime, so
// they never show up in the main binary's ldd closure.
func BundleQtPlugins(pluginRoot, bundleLibDir string, deps *[]Dependency) error {
	bundled := make(map[string]bool, len(*deps))
	for _, dep := range *deps {
		bundled[dep.Name] = true
	}

	destRoot := filepath.Join(bundleLibDir, "qt", "plugins")
	for _, category := range qtPluginCategories {
		srcDir := filepath.Join(pluginRoot, category)
		entries, err := os.ReadDir(srcDir)
		if err != nil {
			continue // this Qt install doesn't have this category
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".so") {
				continue
			}
			src := filepath.Join(srcDir, entry.Name())
			dst := filepath.Join(destRoot, category, entry.Name())
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			if err := copyFile(src, dst, 0o755); err != nil {
				return fmt.Errorf("copying Qt plugin %s: %w", entry.Name(), err)
			}

			pluginDeps, err := ResolveDependencies(src, false)
			if err != nil {
				return fmt.Errorf("resolving dependencies for Qt plugin %s: %w", entry.Name(), err)
			}
			for _, pd := range pluginDeps {
				if !pd.Bundled || bundled[pd.Name] {
					continue
				}
				bundled[pd.Name] = true
				if err := copyFile(pd.Source, filepath.Join(bundleLibDir, pd.Name), 0o755); err != nil {
					return fmt.Errorf("copying %s (dependency of Qt plugin %s): %w", pd.Name, entry.Name(), err)
				}
				pd.Reason = fmt.Sprintf("dependency of Qt plugin %s/%s", category, entry.Name())
				*deps = append(*deps, pd)
			}
		}
	}
	return nil
}
