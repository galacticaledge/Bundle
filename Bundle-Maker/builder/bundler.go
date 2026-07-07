package builder

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Options struct {
	Name         string
	Icon         string
	BundleGlibc  bool
	Isolate      bool
	CopySiblings bool
	CopyDirs     []string
}

func CreateBundleStructure(path string) error {
	paths := []string{"/usr/bin", "/usr/lib", "/usr/share", "/home/user", "/tmp"}
	for _, bundlePath := range paths {
		if err := os.MkdirAll(path+bundlePath, 0755); err != nil {
			return err
		}
	}

	return nil
}

// PackageBinaryAndDependencies copies binary into bundlePath/usr/bin, resolves
// and copies its shared library dependencies into bundlePath/usr/lib, writes a
// dependencies manifest, and drops an AppRun launcher at the bundle root.
func PackageBinaryAndDependencies(binary string, bundlePath string, bundleGlibc, isolate, copySiblings bool) error {
	binName := filepath.Base(binary)
	binDestDir := filepath.Join(bundlePath, "usr", "bin")
	if err := copyFile(binary, filepath.Join(binDestDir, binName), 0o755); err != nil {
		return fmt.Errorf("copying binary: %w", err)
	}

	if copySiblings {
		if err := CopySiblingFiles(binary, binDestDir); err != nil {
			return fmt.Errorf("copying sibling resource files: %w", err)
		}
	}

	deps, err := ResolveDependencies(binary, bundleGlibc)
	if err != nil {
		return fmt.Errorf("resolving dependencies: %w", err)
	}
	libDir := filepath.Join(bundlePath, "usr", "lib")
	if err := CopyDependencies(deps, libDir); err != nil {
		return err
	}

	qtBundled := false
	if major, ok := detectQtMajorVersion(deps); ok {
		if pluginDir, err := qtPluginDir(major); err != nil {
			fmt.Fprintf(os.Stderr, "warning: Qt %s detected but its plugin directory could not be located (%v); the bundle may fail to start a GUI\n", major, err)
		} else if err := BundleQtPlugins(pluginDir, libDir, &deps); err != nil {
			return fmt.Errorf("bundling Qt plugins: %w", err)
		} else {
			qtBundled = true
		}
	}

	if err := WriteManifest(deps, filepath.Join(bundlePath, "usr", "share", "bundle", "dependencies.json")); err != nil {
		return fmt.Errorf("writing dependencies manifest: %w", err)
	}

	appRun, err := buildAppRun(binName, deps, bundleGlibc, qtBundled, isolate)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundlePath, "AppRun"), []byte(appRun), 0o755); err != nil {
		return fmt.Errorf("writing AppRun: %w", err)
	}

	return nil
}

func buildAppRun(binName string, deps []Dependency, bundleGlibc, qtBundled, isolate bool) (string, error) {
	lines := []string{
		"#!/bin/sh",
		`HERE="$(dirname "$(readlink -f "$0")")"`,
		`export HERE`,
	}

	if qtBundled {
		lines = append(lines, `export QT_PLUGIN_PATH="$HERE/usr/lib/qt/plugins"`)
	}

	var innerCmd string
	if bundleGlibc {
		var interpreter string
		for _, dep := range deps {
			if dep.Interpreter && dep.Bundled {
				interpreter = dep.Name
				break
			}
		}
		if interpreter == "" {
			return "", fmt.Errorf("--bundle-libc requested but no dynamic linker (ld-linux) was found for %s", binName)
		}
		innerCmd = fmt.Sprintf(`"$HERE/usr/lib/%s" --library-path "$HERE/usr/lib" "$HERE/usr/bin/%s"`, interpreter, binName)
	} else {
		lines = append(lines, `export LD_LIBRARY_PATH="$HERE/usr/lib:$LD_LIBRARY_PATH"`)
		innerCmd = fmt.Sprintf(`"$HERE/usr/bin/%s"`, binName)
	}

	if !isolate {
		lines = append(lines, fmt.Sprintf(`exec %s "$@"`, innerCmd))
		return strings.Join(lines, "\n") + "\n", nil
	}

	// Isolate in new user/PID/UTS/IPC namespaces via bwrap (the same engine
	// Flatpak uses). The host root is bound in read-only so libraries,
	// fonts, DNS config, and display sockets (X11/Wayland) keep working
	// unmodified; $HOME is then shadowed with a private, writable directory
	// bundled inside the .app so the app can't see or pollute the real one.
	// /tmp gets a fresh writable tmpfs of its own: the blanket read-only
	// root bind would otherwise make /tmp read-only too, and most GUI apps
	// fail silently very early without it (lock files, shared memory,
	// crash-handler pipes) — no coredump, no error, just a near-instant
	// clean exit, which looks exactly like a crash from the outside.
	// Network is left shared. This isn't a full sandbox — anything else
	// under the real $HOME is still readable (just not writable).
	//
	// The bundle itself commonly lives under the real $HOME (~/Downloads,
	// ~/Applications, ...), so shadowing $HOME would also hide the bundle's
	// own files from itself. Re-bind $HERE explicitly afterwards — bwrap
	// applies binds in order, so this narrower, later bind wins back the
	// bundle's own subtree.
	//
	// Many GUI apps (Kate/KDE apps included) daemonize: the launched
	// process forks a detached background instance and immediately exits
	// itself. Bwrap's outer supervisor only waits for the exact command it
	// was told to run — once that first process exits it tears the whole
	// sandbox down with SIGKILL, including the detached instance, which
	// hasn't even finished starting up yet. --as-pid-1 makes our own
	// wrapper the namespace's PID 1, so the orphaned daemon reparents to
	// *us* instead of disappearing; the polling loop then keeps the
	// wrapper (and so the sandbox) alive for as long as any process still
	// runs from the bundled binary's path.
	lines = append(lines,
		`mkdir -p "$HERE/home/user"`,
		"exec bwrap \\",
		"    --ro-bind / / \\",
		"    --dev /dev \\",
		"    --proc /proc \\",
		"    --tmpfs /tmp \\",
		"    --unshare-user \\",
		"    --unshare-pid \\",
		"    --unshare-uts \\",
		"    --unshare-ipc \\",
		"    --die-with-parent \\",
		"    --as-pid-1 \\",
		`    --bind "$HERE/home/user" "$HOME" \`,
		`    --ro-bind "$HERE" "$HERE" \`,
		fmt.Sprintf(`    -- sh -c '%s "$@" & sleep 1; while pgrep -f "$HERE/usr/bin/%s" >/dev/null 2>&1; do sleep 1; done' sh "$@"`, innerCmd, binName),
	)
	return strings.Join(lines, "\n") + "\n", nil
}

// copyTree recursively copies srcDir into destDir, preserving structure,
// symlinks, and permissions. If skip is non-nil, it's called with each
// entry's absolute source path; returning true omits that entry (and,
// for a directory, everything under it).
func copyTree(srcDir, destDir string, skip func(absPath string) bool) error {
	return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		absPath, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if skip != nil && skip(absPath) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(destDir, rel)

		switch {
		case d.IsDir():
			return os.MkdirAll(dest, 0o755)
		case d.Type()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			os.Remove(dest)
			return os.Symlink(target, dest)
		default:
			info, err := d.Info()
			if err != nil {
				return err
			}
			return copyFile(path, dest, info.Mode().Perm())
		}
	})
}

// CopySiblingFiles copies everything else in binary's source directory
// (skipping the binary itself, already copied separately) into destDir,
// preserving the relative directory structure. Some apps (Chromium/Brave,
// Steam, ...) resolve resource files — ICU data, locale/resource packs,
// bundled private shared libraries loaded via dlopen — relative to their
// own executable's directory rather than through ldd or a plugin loader,
// so without these siblings alongside the copied binary they can't find
// them and fail (sometimes by deliberately crashing on startup).
func CopySiblingFiles(binary, destDir string) error {
	binAbs, err := filepath.Abs(binary)
	if err != nil {
		return err
	}
	return copyTree(filepath.Dir(binary), destDir, func(absPath string) bool {
		return absPath == binAbs
	})
}

// CopyExtraDirs copies each given directory into the same absolute path
// under bundlePath, mirroring the bundle's FHS-style layout — e.g.
// /usr/share/supertuxkart/data lands at bundlePath/usr/share/supertuxkart/data.
// This is for resource directories an app needs that live somewhere other
// than next to its binary (so --copy-siblings wouldn't reach them) and are
// looked up via a fixed absolute path baked into the binary rather than one
// resolved relative to it.
func CopyExtraDirs(dirs []string, bundlePath string) error {
	for _, dir := range dirs {
		absDir, err := filepath.Abs(dir)
		if err != nil {
			return fmt.Errorf("resolving %s: %w", dir, err)
		}
		info, err := os.Stat(absDir)
		if err != nil {
			return fmt.Errorf("reading %s: %w", dir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		dest := filepath.Join(bundlePath, absDir)
		if err := copyTree(absDir, dest, nil); err != nil {
			return fmt.Errorf("copying %s: %w", dir, err)
		}
	}
	return nil
}

func installIcon(bundlePath, iconPath string) error {
	dest := filepath.Join(bundlePath, "usr", "share", "icons", "hicolor", "256x256", "apps", "icon"+filepath.Ext(iconPath))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return copyFile(iconPath, dest, 0o644)
}

func Bundle(binary string, options Options) error {
	bundlePath := fmt.Sprintf("dist/%s.app", options.Name)
	if err := os.MkdirAll(bundlePath, 0755); err != nil {
		return err
	}
	if err := CreateBundleStructure(bundlePath); err != nil {
		return err
	}
	if err := PackageBinaryAndDependencies(binary, bundlePath, options.BundleGlibc, options.Isolate, options.CopySiblings); err != nil {
		return err
	}
	if options.Icon != "" {
		if err := installIcon(bundlePath, options.Icon); err != nil {
			return fmt.Errorf("installing icon: %w", err)
		}
	}
	if len(options.CopyDirs) > 0 {
		if err := CopyExtraDirs(options.CopyDirs, bundlePath); err != nil {
			return err
		}
	}

	return nil
}

func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return nil
}
