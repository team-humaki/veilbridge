package notices

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	componentsHead = "Components"
	textsHead      = "License texts"
)

// Render writes the notices file: the components with their license names
// and source notices, then each distinct license text once. Many components
// share a text word for word, and the file is stored on a router's flash.
func Render(list []Component, arches []string) []byte {
	list = append([]Component{}, list...)
	sortComponents(list)

	number := map[string]int{}
	var texts []string
	for _, c := range list {
		for _, t := range c.Texts {
			if number[t] == 0 {
				texts = append(texts, t)
				number[t] = len(texts)
			}
		}
	}

	var targets []string
	for _, a := range arches {
		targets = append(targets, "linux/"+a)
	}
	var b bytes.Buffer
	b.WriteString("VeilBridge third-party notices\n==============================\n\n")
	b.WriteString("VeilBridge is released under the MIT license; its text is in the LICENSE file\n")
	b.WriteString("next to this one. The veilbridged binary also contains the software listed\n")
	b.WriteString("below, each under its own license. This file is generated from the build:\n")
	fmt.Fprintf(&b, "the Go modules compiled in for %s, and the npm packages\n", strings.Join(targets, " and "))
	b.WriteString("in the web panel embedded in the binary.\n\n")

	b.WriteString(componentsHead + "\n" + strings.Repeat("-", len(componentsHead)) + "\n\n")
	for _, c := range list {
		refs := make([]string, 0, len(c.Texts))
		for _, t := range c.Texts {
			refs = append(refs, fmt.Sprintf("[%d]", number[t]))
		}
		fmt.Fprintf(&b, "%s\n    License: %s, text %s\n", c.ID(), c.License, strings.Join(refs, ", "))
		if len(c.Notices) > 0 {
			b.WriteString("    Notices in its source:\n")
			for _, n := range c.Notices {
				fmt.Fprintf(&b, "        %s\n", n)
			}
		}
		b.WriteString("\n")
	}

	b.WriteString(textsHead + "\n" + strings.Repeat("-", len(textsHead)) + "\n")
	for i, t := range texts {
		fmt.Fprintf(&b, "\n======== [%d] ========\n\n%s\n", i+1, t)
	}
	return b.Bytes()
}

var componentLine = regexp.MustCompile(`^\S.* \S+ \([^()]+\)$`)

// listedIDs returns the component lines of a notices file.
func listedIDs(data []byte) []string {
	var out []string
	in := false
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case line == componentsHead:
			in = true
		case line == textsHead:
			return out
		case in && componentLine.MatchString(line):
			out = append(out, line)
		}
	}
	return out
}

// Verify checks a notices file against what the build contains now. It names
// what is missing or stale, and accepts nothing short of the exact file the
// build produces: a notice edited by hand is a notice nobody can vouch for.
func Verify(data []byte, list []Component, arches []string) error {
	want := map[string]bool{}
	for _, c := range list {
		want[c.ID()] = true
	}
	var problems []string
	have := map[string]bool{}
	for _, id := range listedIDs(data) {
		have[id] = true
		if !want[id] {
			problems = append(problems, "listed but not in the build: "+id)
		}
	}
	for id := range want {
		if !have[id] {
			problems = append(problems, "in the build but not listed: "+id)
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("the notices do not match the build:\n  %s", strings.Join(problems, "\n  "))
	}
	if !bytes.Equal(data, Render(list, arches)) {
		return fmt.Errorf("the notices list the right components, but a license text or a notice differs from what the build produces")
	}
	return nil
}
