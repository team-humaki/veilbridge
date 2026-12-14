package notices

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WebBuild describes the web panel build whose contents are listed.
type WebBuild struct {
	// Dir is the web/ directory, where package.json and node_modules are.
	Dir string
	// Maps is a build of the panel with source maps: the maps say which
	// packages really reached the bundle. The dependency tree cannot say
	// that - it also holds the build tools.
	Maps string
	// Bundle is the build that gets embedded into the binary. The scripts
	// in it must be byte for byte the ones the maps describe.
	Bundle string
}

// buildTools put small helpers of their own into every bundle (module
// preloading, the component export wrapper, the module runtime). Source maps
// do not name them, so they are listed here.
var buildTools = []buildTool{
	// The license file goes on to list what vite itself bundles; none of
	// that reaches the panel. The module preload polyfill vite puts at the
	// top of the bundle is adapted from es-module-shims; vite's source said
	// so until the polyfill moved into rolldown (vite 7:
	// packages/vite/src/node/plugins/modulePreloadPolyfill.ts).
	{name: "vite", cutAt: "# Licenses of bundled dependencies", adapted: []adaptedCode{{
		// A name the polyfill alone uses; the word "modulepreload" also
		// appears in vite's own preload helper.
		marker: "relList",
		text: "es-module-shims (https://github.com/guybedford/es-module-shims):\n" +
			"the module preload polyfill at the top of the web bundle is adapted from it.\n\n" +
			esModuleShimsLicense,
	}}},
	// rolldown's module runtime descends from esbuild's and rollup's. Their
	// licenses are in a separate file; newer versions go on to list there
	// the libraries the tool only bundles for its own use.
	{name: "rolldown", derived: "THIRD-PARTY-LICENSE", derivedEnd: "The following MIT license applies to"},
	{name: "@vitejs/plugin-vue"},
}

// esModuleShimsLicense is the LICENSE file of es-module-shims.
const esModuleShimsLicense = "MIT License\n\nCopyright (C) 2018-2021 Guy Bedford\n\n" + mitText

// adaptedCode is third-party code that a build tool adapted into the helper
// it adds to the bundle, where neither the source maps nor the tool's own
// license files show it. Nothing can find such code by itself: each entry
// was found by a person and is kept here by hand.
type adaptedCode struct {
	// marker is a string the helper leaves in the bundle; without it the
	// helper is not there and the text is not needed.
	marker string
	// text is printed as it is: where the code comes from, and its license.
	text string
}

type buildTool struct {
	name string
	// adapted lists the code of others inside the tool's helper.
	adapted []adaptedCode
	// cutAt drops the rest of the license file from the line starting so.
	cutAt string
	// derived is a second file with the licenses of the code the tool
	// derives from: sections divided by "---" lines, read up to the line
	// that starts with derivedEnd, or whole when no line does.
	derived, derivedEnd string
}

// derivedTexts reads the licenses of the code a build tool derives from.
// Nothing is guessed about a file laid out in another way: every section
// read here has to be a license text the package recognises, so prose that
// starts a new kind of section stops the build until a person has read it.
func derivedTexts(dir string, tool buildTool) ([]string, error) {
	body, err := os.ReadFile(filepath.Join(dir, tool.derived))
	if err != nil {
		return nil, fmt.Errorf("build tool %s: %w", tool.name, err)
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	if end := strings.Index(text, "\n"+tool.derivedEnd); end >= 0 {
		text = text[:end]
	}
	var out []string
	for _, section := range strings.Split(text, "\n---\n") {
		if section = normalize(section); section != "" {
			out = append(out, section)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("build tool %s: no license text at the top of %s", tool.name, tool.derived)
	}
	return out, nil
}

// ownSources is where the panel's own code lives, relative to web/. A source
// anywhere else that is not in a package is not ours to wave through.
const ownSources = "src/"

type sourceMap struct {
	Sources        []string  `json:"sources"`
	SourcesContent []*string `json:"sourcesContent"`
}

type packageJSON struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	License      json.RawMessage   `json:"license"`
	Dependencies map[string]string `json:"dependencies"`
}

func readPackage(dir string) (packageJSON, error) {
	var p packageJSON
	body, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return p, fmt.Errorf("%s/package.json: %w", dir, err)
	}
	if p.Name == "" || p.Version == "" {
		return p, fmt.Errorf("%s/package.json has no name or version", dir)
	}
	return p, nil
}

// license returns the package's own claim when it is a single plain name.
func (p packageJSON) license() string {
	var s string
	if json.Unmarshal(p.License, &s) != nil || strings.ContainsAny(s, " ()") {
		return ""
	}
	return s
}

// packageDir returns the directory of the package a source belongs to: the
// path up to and including the package name after the last node_modules. It
// reports false for a source that is in no package. The path is kept whole,
// so that a copy nested in another package, or in a workspace, is read where
// it lies and not where a copy of the same name was hoisted.
func packageDir(source string) (string, bool) {
	parts := strings.Split(filepath.ToSlash(source), "/")
	last := -1
	for i, p := range parts {
		if p == "node_modules" {
			last = i
		}
	}
	if last < 0 || last+1 >= len(parts) {
		return "", false
	}
	end := last + 2
	if strings.HasPrefix(parts[last+1], "@") {
		end++
	}
	if end > len(parts)-1 {
		return "", false
	}
	return strings.Join(parts[:end], "/"), true
}

// sameBundle proves that the maps describe the embedded bundle: every script
// in the bundle has a map, and is identical to the script the map came with.
func sameBundle(w WebBuild) error {
	scripts := 0
	err := filepath.WalkDir(w.Bundle, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".js" {
			return err
		}
		scripts++
		rel, _ := filepath.Rel(w.Bundle, path)
		twin := filepath.Join(w.Maps, rel)
		if _, err := os.Stat(twin + ".map"); err != nil {
			return fmt.Errorf("%s is in the bundle and has no source map in %s", rel, w.Maps)
		}
		a, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(twin)
		if err != nil {
			return err
		}
		if !bytes.Equal(a, b) {
			return fmt.Errorf("%s differs between the bundle and the source-map build", rel)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if scripts == 0 {
		return fmt.Errorf("no scripts in the bundle %s", w.Bundle)
	}
	return nil
}

// bundleContains reports whether any script of the bundle has the marker.
func bundleContains(bundle, marker string) (bool, error) {
	found := false
	err := filepath.WalkDir(bundle, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".js" || found {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		found = bytes.Contains(body, []byte(marker))
		return nil
	})
	return found, err
}

// NPMComponents returns the npm packages whose code is in the web bundle,
// the build tools that add helpers to it, and the copyright notices found in
// the panel's own sources.
func NPMComponents(w WebBuild) (list []Component, own []string, err error) {
	if err := sameBundle(w); err != nil {
		return nil, nil, err
	}
	webDir, err := filepath.Abs(w.Dir)
	if err != nil {
		return nil, nil, err
	}
	// Package directory -> the contents of its sources in the bundle.
	sources := map[string][]string{}
	err = filepath.WalkDir(w.Maps, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".map" {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var m sourceMap
		if err := json.Unmarshal(body, &m); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if len(m.Sources) == 0 || len(m.SourcesContent) != len(m.Sources) {
			return fmt.Errorf("%s: %d sources, %d with content", path, len(m.Sources), len(m.SourcesContent))
		}
		mapDir, err := filepath.Abs(filepath.Dir(path))
		if err != nil {
			return err
		}
		for i, s := range m.Sources {
			if m.SourcesContent[i] == nil {
				return fmt.Errorf("%s: no content for %s", path, s)
			}
			content := *m.SourcesContent[i]
			// Every source is accounted for by where it is: a package
			// under node_modules, or the panel's own code. One that is
			// neither would otherwise drop out of the list unnoticed.
			rel, err := filepath.Rel(webDir, filepath.Join(mapDir, filepath.FromSlash(s)))
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("%s: source %s is outside %s", path, s, w.Dir)
			}
			rel = filepath.ToSlash(rel)
			switch dir, ok := packageDir(rel); {
			case ok:
				sources[dir] = append(sources[dir], content)
			case strings.HasPrefix(rel, ownSources):
				own = append(own, noticeLines(content)...)
			default:
				return fmt.Errorf("%s: source %s is neither in a package under node_modules nor in %s/%s", path, s, w.Dir, ownSources)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	// npm may install one version of a package in two places; that is one
	// component, read from the first directory in order.
	dirs := make([]string, 0, len(sources))
	for dir := range sources {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	type bundledPackage struct {
		pkg   packageJSON
		dir   string
		found []string
	}
	packages := map[string]*bundledPackage{}
	var ids []string
	bundled := map[string]bool{}
	for _, dir := range dirs {
		p, err := readPackage(filepath.Join(w.Dir, filepath.FromSlash(dir)))
		if err != nil {
			return nil, nil, err
		}
		bundled[p.Name] = true
		id := p.Name + "@" + p.Version
		b := packages[id]
		if b == nil {
			b = &bundledPackage{pkg: p, dir: dir}
			packages[id] = b
			ids = append(ids, id)
		}
		for _, content := range sources[dir] {
			b.found = append(b.found, noticeLines(content)...)
		}
	}
	for _, id := range ids {
		p, dir, found := packages[id].pkg, packages[id].dir, packages[id].found
		c := Component{Kind: KindNPM, Name: p.Name, Version: p.Version}
		licenses, noticeFiles, err := licenseTexts([]string{filepath.Join(w.Dir, filepath.FromSlash(dir))}, "")
		if err != nil {
			return nil, nil, err
		}
		if len(licenses) == 0 && p.license() == "MIT" && len(newNotices(found, nil)) > 0 {
			// No license file, but the package names MIT and its bundled
			// source carries the copyright: the notice is that line plus the
			// standard permission text.
			licenses = []string{mitText}
		}
		if err := c.finish(licenses, noticeFiles, found, p.license()); err != nil {
			return nil, nil, err
		}
		list = append(list, c)
	}

	for _, tool := range buildTools {
		dir := filepath.Join(w.Dir, "node_modules", filepath.FromSlash(tool.name))
		p, err := readPackage(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("build tool %s is not installed: the toolchain changed, review which tools add code to the bundle", tool.name)
		} else if err != nil {
			return nil, nil, err
		}
		c := Component{Kind: KindTool, Name: p.Name, Version: p.Version}
		licenses, noticeFiles, err := licenseTexts([]string{dir}, tool.cutAt)
		if err != nil {
			return nil, nil, err
		}
		if tool.derived != "" {
			more, err := derivedTexts(dir, tool)
			if err != nil {
				return nil, nil, err
			}
			licenses = append(licenses, more...)
		}
		if err := c.finish(licenses, noticeFiles, nil, p.license()); err != nil {
			return nil, nil, err
		}
		for _, a := range tool.adapted {
			in, err := bundleContains(w.Bundle, a.marker)
			if err != nil {
				return nil, nil, err
			}
			if in {
				c.Texts = append(c.Texts, a.text)
			}
		}
		list = append(list, c)
	}

	if err := directDepsBundled(w.Dir, bundled); err != nil {
		return nil, nil, err
	}
	sortComponents(list)
	return list, own, nil
}

// directDepsBundled is the guard against a list that silently shrinks: every
// package the panel declares as a dependency must show up in the bundle,
// itself or through what it depends on (vue, for one, only re-exports
// @vue/*). A declared dependency with no trace in the bundle means either
// the reading of the maps broke or the dependency is dead.
func directDepsBundled(webDir string, bundled map[string]bool) error {
	root, err := readPackage(webDir)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(root.Dependencies))
	for name := range root.Dependencies {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return fmt.Errorf("%s/package.json declares no dependencies", webDir)
	}
	for _, name := range names {
		visited := map[string]bool{}
		queue := []string{name}
		found := false
		for len(queue) > 0 && !found {
			n := queue[0]
			queue = queue[1:]
			if visited[n] {
				continue
			}
			visited[n] = true
			if bundled[n] {
				found = true
				break
			}
			p, err := readPackage(filepath.Join(webDir, "node_modules", filepath.FromSlash(n)))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			for dep := range p.Dependencies {
				queue = append(queue, dep)
			}
		}
		if !found {
			return fmt.Errorf("dependency %s is declared in package.json and nothing of it is in the bundle", name)
		}
	}
	return nil
}
