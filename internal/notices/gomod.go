package notices

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
)

// GoBuild describes the build whose contents are listed.
type GoBuild struct {
	// Dir is the repository root.
	Dir string
	// Package is the command being shipped, "./cmd/veilbridged".
	Package string
	// Tags are the build tags of the release build.
	Tags string
	// Arches are the GOARCH values released for linux. A file such as
	// zsyscall_linux_arm64.go may pull in what another CPU does not.
	Arches []string
}

type listedModule struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *listedModule
}

type listedPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *listedModule
	GoFiles    []string
	SFiles     []string
	CgoFiles   []string
	CFiles     []string
	HFiles     []string
	Error      *struct{ Err string }
}

func (p listedPackage) sources() []string {
	var out []string
	for _, group := range [][]string{p.GoFiles, p.SFiles, p.CgoFiles, p.CFiles, p.HFiles} {
		for _, f := range group {
			out = append(out, filepath.Join(p.Dir, f))
		}
	}
	return out
}

func goTool(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// goPackages lists every package compiled into the command for one CPU.
func goPackages(b GoBuild, arch string) ([]listedPackage, error) {
	env := []string{"GOOS=linux", "GOARCH=" + arch, "CGO_ENABLED=0"}
	out, err := goTool(b.Dir, env, "list", "-deps", "-json", "-tags", b.Tags, b.Package)
	if err != nil {
		return nil, err
	}
	var pkgs []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list output: %w", err)
		}
		if p.Error != nil {
			return nil, fmt.Errorf("go list: %s: %s", p.ImportPath, p.Error.Err)
		}
		pkgs = append(pkgs, p)
	}
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("go list returned no packages for %s", b.Package)
	}
	return pkgs, nil
}

// replacedName is how a replaced module is listed: under both names, since
// the code and the license are the replacement's and the import path is the
// original's.
func replacedName(path, replacement string) string {
	if replacement == path {
		return path
	}
	return path + " => " + replacement
}

// goSet is what one module contributes to the build.
type goSet struct {
	name, version, root string
	dirs                map[string]bool
	files               map[string]bool
}

// GoComponents returns the Go standard library and every module compiled
// into the command on any of the released CPUs, plus the copyright notices
// found in this repository's own compiled-in files.
func GoComponents(b GoBuild) (list []Component, own []string, err error) {
	sets := map[string]*goSet{}
	ownFiles := map[string]bool{}
	for _, arch := range b.Arches {
		pkgs, err := goPackages(b, arch)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range pkgs {
			var key, version, root string
			switch {
			case p.Standard:
				key = stdlibName
			case p.Module == nil:
				return nil, nil, fmt.Errorf("package %s belongs to no module", p.ImportPath)
			case p.Module.Main:
				for _, f := range p.sources() {
					ownFiles[f] = true
				}
				continue
			default:
				m := p.Module
				key, version, root = m.Path, m.Version, m.Dir
				if m.Replace != nil {
					// A replaced module ships the replacement's code. One
					// replaced by a local directory has no version to name
					// and may be edited at will: not something to release.
					if m.Replace.Version == "" {
						return nil, nil, fmt.Errorf("module %s is replaced by the local directory %s; a release cannot list code that has no version", m.Path, m.Replace.Path)
					}
					key, root, version = replacedName(m.Path, m.Replace.Path), m.Replace.Dir, m.Replace.Version
				}
				if root == "" {
					return nil, nil, fmt.Errorf("module %s has no directory in the module cache", m.Path)
				}
			}
			s := sets[key]
			if s == nil {
				s = &goSet{name: key, version: version, root: root, dirs: map[string]bool{}, files: map[string]bool{}}
				sets[key] = s
			} else if s.version != version {
				return nil, nil, fmt.Errorf("module %s is built at %s and %s on different CPUs", key, s.version, version)
			}
			s.dirs[p.Dir] = true
			for _, f := range p.sources() {
				s.files[f] = true
			}
		}
	}

	std := sets[stdlibName]
	if std == nil {
		return nil, nil, errors.New("the build lists no standard library packages")
	}
	out, err := goTool(b.Dir, nil, "env", "GOROOT", "GOVERSION")
	if err != nil {
		return nil, nil, err
	}
	env := strings.Fields(string(out))
	if len(env) != 2 {
		return nil, nil, fmt.Errorf("go env GOROOT GOVERSION printed %q", out)
	}
	std.root, std.version = env[0], env[1]

	for _, s := range sets {
		c := Component{Kind: KindGo, Name: s.name, Version: s.version}
		licenses, noticeFiles, err := licenseTexts(licenseDirs(s), "")
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", c.ID(), err)
		}
		found, err := noticesIn(s.files)
		if err != nil {
			return nil, nil, err
		}
		if err := c.finish(licenses, noticeFiles, found, ""); err != nil {
			return nil, nil, err
		}
		list = append(list, c)
	}
	own, err = noticesIn(ownFiles)
	if err != nil {
		return nil, nil, err
	}
	sortComponents(list)
	return list, own, nil
}

// licenseDirs is the module root and, for a module (not the standard
// library, whose one license covers the tree), every directory between the
// root and a compiled-in package: a subtree may carry its own license.
func licenseDirs(s *goSet) []string {
	dirs := map[string]bool{s.root: true}
	if s.name != stdlibName {
		for d := range s.dirs {
			for strings.HasPrefix(d, s.root) && d != s.root {
				dirs[d] = true
				d = filepath.Dir(d)
			}
		}
	}
	out := make([]string, 0, len(dirs))
	for d := range dirs {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func noticesIn(files map[string]bool) ([]string, error) {
	paths := make([]string, 0, len(files))
	for f := range files {
		paths = append(paths, f)
	}
	sort.Strings(paths)
	var out []string
	for _, f := range paths {
		body, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		out = append(out, noticeLines(string(body))...)
	}
	return out, nil
}

// CheckBinary compares the list with what the Go linker recorded inside a
// built binary: every module in the binary must be listed at the same
// version, built by the listed toolchain. The binary is the artifact people
// receive, so it has the last word over anything the tree says.
func CheckBinary(path string, list []Component) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if problems := compareBuild(info, list); len(problems) > 0 {
		return fmt.Errorf("%s: %s", path, strings.Join(problems, "; "))
	}
	return nil
}

// compareBuild returns what a binary's build information has that the list
// lacks or states differently.
func compareBuild(info *debug.BuildInfo, list []Component) []string {
	listed := map[string]string{}
	for _, c := range list {
		if c.Kind == KindGo {
			listed[c.Name] = c.Version
		}
	}
	var problems []string
	if got := listed[stdlibName]; got != info.GoVersion {
		problems = append(problems, fmt.Sprintf("built with %s, the notices list %q", info.GoVersion, got))
	}
	if len(info.Deps) == 0 {
		problems = append(problems, "the binary records no modules")
	}
	for _, d := range info.Deps {
		name, version := d.Path, d.Version
		if d.Replace != nil {
			name, version = replacedName(d.Path, d.Replace.Path), d.Replace.Version
		}
		switch got, ok := listed[name]; {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s %s is in the binary and not in the notices", name, version))
		case got != version:
			problems = append(problems, fmt.Sprintf("%s is %s in the binary, %s in the notices", name, version, got))
		}
	}
	return problems
}
