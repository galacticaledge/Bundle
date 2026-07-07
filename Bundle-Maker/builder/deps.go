package builder

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// excludedLibs are core system libraries left off the bundle so the binary
// keeps using the host's glibc/dynamic linker instead of a mismatched copy.
var excludedLibs = []string{
	"libc.so",
	"libm.so",
	"libpthread.so",
	"libdl.so",
	"librt.so",
	"libresolv.so",
	"libnsl.so",
	"libutil.so",
}

type Dependency struct {
	Name        string `json:"name"`
	Source      string `json:"source,omitempty"`
	Bundled     bool   `json:"bundled"`
	Reason      string `json:"reason,omitempty"`
	Interpreter bool   `json:"interpreter,omitempty"`
}

// classifyExecutable sniffs the first bytes of path to tell an ELF binary
// (ldd's only valid input) apart from a shebang script, which ldd rejects
// with a bare "not a dynamic executable" exit status.
func classifyExecutable(path string) (isELF bool, isScript bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return false, false, err
	}
	defer f.Close()

	var header [4]byte
	n, err := f.Read(header[:])
	if err != nil && err != io.EOF {
		return false, false, err
	}

	if n >= 4 && header == [4]byte{0x7f, 'E', 'L', 'F'} {
		return true, false, nil
	}
	if n >= 2 && header[0] == '#' && header[1] == '!' {
		return false, true, nil
	}
	return false, false, nil
}

func isExcluded(name string) bool {
	for _, ex := range excludedLibs {
		if strings.HasPrefix(name, ex) {
			return true
		}
	}
	return false
}

// ResolveDependencies runs ldd against binaryPath and classifies each shared
// library it finds as bundled, excluded (core system lib), or unresolved.
// When bundleGlibc is true, glibc-family libs and the ELF interpreter (the
// dynamic linker itself, e.g. ld-linux-x86-64.so.2) are bundled too instead
// of being left for the host to provide.
//
// ldd only understands ELF binaries — for anything else (a shell script
// launcher, say) there's simply no shared-library closure to resolve, so
// this returns no dependencies rather than erroring. --copy-siblings and
// --copy-dir are how a script's actual runtime data gets into the bundle.
func ResolveDependencies(binaryPath string, bundleGlibc bool) ([]Dependency, error) {
	isELFBinary, _, err := classifyExecutable(binaryPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", binaryPath, err)
	}
	if !isELFBinary {
		return nil, nil
	}

	out, err := exec.Command("ldd", binaryPath).Output()
	if err != nil {
		return nil, fmt.Errorf("running ldd: %w", err)
	}

	var deps []Dependency
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		name := fields[0]
		if strings.Contains(name, "linux-vdso") {
			continue // kernel-provided, never a real file
		}

		if strings.Contains(filepath.Base(name), "ld-linux") {
			// The ELF interpreter has no "=>" in ldd's output: its own path
			// IS the resolved path.
			dep := Dependency{Name: filepath.Base(name), Source: name, Interpreter: true}
			if bundleGlibc {
				dep.Bundled = true
			} else {
				dep.Reason = "excluded: dynamic linker, only needed when bundling glibc"
			}
			deps = append(deps, dep)
			continue
		}

		if len(fields) < 3 || fields[1] != "=>" {
			continue
		}

		switch {
		case fields[2] == "not":
			deps = append(deps, Dependency{Name: name, Reason: "not found on build system"})
		case isExcluded(name) && !bundleGlibc:
			deps = append(deps, Dependency{Name: name, Source: fields[2], Reason: "excluded: core system library"})
		default:
			deps = append(deps, Dependency{Name: name, Source: fields[2], Bundled: true})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return deps, nil
}

// CopyDependencies copies every bundled dependency's shared object into libDir.
func CopyDependencies(deps []Dependency, libDir string) error {
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		return err
	}
	for _, dep := range deps {
		if !dep.Bundled {
			continue
		}
		if err := copyFile(dep.Source, filepath.Join(libDir, dep.Name), 0o755); err != nil {
			return fmt.Errorf("copying %s: %w", dep.Name, err)
		}
	}
	return nil
}

// WriteManifest records what was bundled/excluded/missing for a reproducible,
// inspectable record of the bundle's dependency closure.
func WriteManifest(deps []Dependency, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(deps, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
