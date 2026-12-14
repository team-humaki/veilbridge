package notices

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Kinds of component, as printed after its name.
const (
	KindGo     = "Go module"
	KindNPM    = "npm package"
	KindTool   = "build tool, helper code in the web bundle"
	stdlibName = "Go standard library"
)

// Component is one piece of third-party software inside the binary.
type Component struct {
	Kind    string
	Name    string
	Version string
	// License is the SPDX name read from the texts ("MIT", "Apache-2.0").
	License string
	// Texts are the license and NOTICE files it ships, whole.
	Texts []string
	// Notices are copyright lines found in its compiled-in sources that the
	// texts do not state.
	Notices []string
}

// ID names a component the way the notices file lists it.
func (c Component) ID() string {
	return c.Name + " " + c.Version + " (" + c.Kind + ")"
}

// licenseTexts reads the license and NOTICE files in dirs (nearest first),
// each file once. cutAt, when set, drops everything from the line that
// starts with it: a file that appends the licenses of software we do not
// ship would bury the one that matters.
func licenseTexts(dirs []string, cutAt string) (licenses, notices []string, err error) {
	seen := map[string]bool{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			isLicense, isNotice := textKind(e.Name())
			if e.IsDir() || !(isLicense || isNotice) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if seen[path] {
				continue
			}
			seen[path] = true
			body, err := os.ReadFile(path)
			if err != nil {
				return nil, nil, err
			}
			text := string(body)
			if cutAt != "" {
				if i := strings.Index(text, "\n"+cutAt); i >= 0 {
					text = text[:i]
				}
			}
			text = normalize(text)
			if text == "" {
				continue
			}
			if isLicense {
				licenses = append(licenses, text)
			} else {
				notices = append(notices, text)
			}
		}
	}
	return licenses, notices, nil
}

// finish names the license from the texts and refuses what nobody reviewed.
// claimed is what the package itself says ("" when it says nothing): the two
// must agree, or one of them is wrong and a person has to look.
func (c *Component) finish(licenses, noticeFiles, sourceNotices []string, claimed string) error {
	if len(licenses) == 0 {
		return fmt.Errorf("%s: no license text found", c.ID())
	}
	ids := map[string]bool{}
	for _, t := range licenses {
		found := Identify(t)
		if found == nil {
			return fmt.Errorf("%s: a license text is not a plain MIT, BSD or Apache-2.0 text (sha256 %s); read it and, if it can ship in the binary, record it in readTexts in internal/notices/license.go", c.ID(), sum(normalize(t)))
		}
		for _, id := range found {
			if !reviewed[id] {
				return fmt.Errorf("%s: license %s has not been reviewed for shipping in the binary", c.ID(), id)
			}
			ids[id] = true
		}
	}
	if len(ids) == 0 {
		return fmt.Errorf("%s: no license text found", c.ID())
	}
	names := make([]string, 0, len(ids))
	for id := range ids {
		names = append(names, id)
	}
	sort.Strings(names)
	c.License = strings.Join(names, " AND ")
	if claimed != "" && claimed != c.License {
		return fmt.Errorf("%s: the package says %q, its license text reads as %q", c.ID(), claimed, c.License)
	}
	c.Texts = append(append([]string{}, licenses...), noticeFiles...)
	c.Notices = newNotices(sourceNotices, c.Texts)
	return nil
}

// sortComponents orders the list as it is printed: Go first, the standard
// library on top, then by name.
func sortComponents(list []Component) {
	rank := func(c Component) int {
		switch {
		case c.Kind == KindGo && c.Name == stdlibName:
			return 0
		case c.Kind == KindGo:
			return 1
		case c.Kind == KindNPM:
			return 2
		}
		return 3
	}
	sort.Slice(list, func(i, j int) bool {
		if ri, rj := rank(list[i]), rank(list[j]); ri != rj {
			return ri < rj
		}
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].Version < list[j].Version
	})
}

// Uncovered reports the notices in own (this repository's compiled-in
// sources) that no component carries: a third-party file copied into this
// repository must still be credited in what ships.
func Uncovered(own []string, list []Component) error {
	var have []string
	for _, c := range list {
		for _, t := range c.Texts {
			have = append(have, squash(t))
		}
		for _, n := range c.Notices {
			have = append(have, squash(n))
		}
	}
	var missing []string
next:
	for _, n := range newNotices(own, nil) {
		key := squash(n)
		for _, h := range have {
			if strings.Contains(h, key) {
				continue next
			}
		}
		missing = append(missing, n)
	}
	if len(missing) > 0 {
		return fmt.Errorf("a notice in this repository's own sources is not carried by any listed component:\n  %s", strings.Join(missing, "\n  "))
	}
	return nil
}
