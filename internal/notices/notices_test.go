package notices

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

const bsdConditions = `Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

 * Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

 * Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.
`

const bsdNameClause = `
 * Neither the name Example nor the names of its contributors may be used to
   endorse or promote products derived from this software without specific
   prior written permission.
`

const bsdDisclaimer = `
THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.`

const bsdHead = "Copyright (c) 2015, Example Inc. All rights reserved.\n\n"

const bsd3 = bsdHead + bsdConditions + bsdNameClause + bsdDisclaimer

const gpl = `GNU GENERAL PUBLIC LICENSE
Version 3, 29 June 2007`

func mit(holder string) string {
	return "MIT License\n\nCopyright (c) 2020 " + holder + "\n\n" + mitText
}

func TestIdentify(t *testing.T) {
	// The advertising clause makes it BSD-4-Clause, which nobody reviewed.
	bsd4 := bsdHead + bsdConditions + `
 * All advertising materials mentioning features or use of this software must
   display the following acknowledgement: This product includes software
   developed by Example.
` + bsdNameClause + bsdDisclaimer
	// The JSON License: MIT with one more condition in the middle.
	json := strings.Replace(mit("A"), "THE SOFTWARE IS PROVIDED", "The Software shall be used for Good, not Evil.\n\nTHE SOFTWARE IS PROVIDED", 1)
	cases := []struct {
		name, text, want string
	}{
		{"MIT", mit("A"), "MIT"},
		{"MIT without a copyright line", mitText, "MIT"},
		{"MIT under several copyright lines", "The MIT License (MIT)\n\nCopyright (c) 2012 A\nCopyright (c) 2021 B\n\n" + mitText, "MIT"},
		{"MIT, rewrapped and with typographic quotes", strings.NewReplacer("\n", " ", `"Software"`, "“Software”", `"AS IS"`, "``AS IS''").Replace(mitText), "MIT"},
		{"BSD-3-Clause", bsd3, "BSD-3-Clause"},
		{"BSD-3-Clause, numbered", strings.NewReplacer(" * Redistributions of source", "1. Redistributions of source", " * Redistributions in binary", "2. Redistributions in binary", " * Neither", "3. Neither").Replace(bsd3), "BSD-3-Clause"},
		{"BSD-2-Clause", bsdHead + bsdConditions + bsdDisclaimer, "BSD-2-Clause"},
		{"copyleft", gpl, ""},
		{"MIT followed by another license", mit("A") + "\n\n" + gpl, ""},
		{"MIT with one more condition", json, ""},
		{"a condition above MIT", "Copyright (c) 2020 A\nNot for commercial use.\n\n" + mitText, ""},
		{"a condition on the copyright line", "Copyright (c) 2020 A. Use by any government is prohibited without the copyright holder's written consent.\n\n" + mitText, ""},
		{"a second sentence on the copyright line", "Copyright (c) 2020 Example Corporation. Government agencies are excluded.\n\n" + mitText, ""},
		{"a holder with short forms and all rights reserved", "Copyright (c) 2015, Daniel G. Example, Inc. All rights reserved.\nCopyright (C) 2017-2023 Example LLC. All Rights Reserved.\nCopyright (c) Some One <one@example.com> (https://example.com/one)\n\n" + mitText, "MIT"},
		{"a condition dressed as a copyright line", "(c) The Software may not be used for military purposes.\n\n" + mitText, ""},
		{"a condition dressed as a title", "no commercial use is permitted under this license\n\n" + mitText, ""},
		{"a heading that is not a license name", "# Tool core license\n\n" + mit("A"), ""},
		{"a condition in the name clause of BSD", strings.Replace(bsd3, "Neither the name Example nor", "Neither the name of Example. This software may not be sold, nor", 1), ""},
		{"BSD speaking for someone else", strings.Replace(bsd3, "PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS", "PROVIDED BY EXAMPLE FOR EVALUATION ONLY", 1), ""},
		{"BSD under a company name with punctuation", strings.Replace(bsd3, "Neither the name Example nor", "Neither the name of Example, Inc. (U.S.) nor", 1), "BSD-3-Clause"},
		{"MIT with the Commons Clause on top", "\"Commons Clause\" License Condition v1.0\n\nThe grant of rights under the License will not include the right to Sell the Software.\n\n" + mit("A"), ""},
		{"a license that only names Apache-2.0", "Business Source License 1.1\n\nChange License: Apache License, Version 2.0\n", ""},
		{"BSD with an advertising clause", bsd4, ""},
		{"BSD with a clause removed by hand", strings.Replace(bsd3, "this\n   list of conditions and the following disclaimer.", "this\n   list of conditions.", 1), ""},
		{"no license at all", "All rights reserved.", ""},
	}
	for _, tc := range cases {
		if got := strings.Join(Identify(tc.text), " AND "); got != tc.want {
			t.Errorf("%s: Identify = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The Apache License is recognised by the checksum of its fixed text, so the
// test reads a real copy of it.
func TestIdentifyApache(t *testing.T) {
	body, err := os.ReadFile("testdata/Apache-2.0.txt")
	if err != nil {
		t.Fatal(err)
	}
	apache := string(body)
	if got := strings.Join(Identify(apache), " AND "); got != "Apache-2.0" {
		t.Fatalf("the Apache License 2.0 reads as %q", got)
	}
	changed := map[string]string{
		"a word changed in the terms": strings.Replace(apache, "royalty-free", "royalty-bearing", 1),
		"a condition added after it":  apache + "\n\nCommons Clause: the License does not grant the right to Sell the Software.\n",
		"a condition added before it": "Not for commercial use.\n\n" + apache,
		"a condition in the appendix": strings.Replace(apache, "Copyright [yyyy] [name of copyright owner]", "Copyright 2020 A. Not for commercial use.", 1),
		"the terms cut short":         apache[:len(apache)/2],
	}
	for name, text := range changed {
		if text == apache {
			t.Fatalf("test setup: %s changed nothing", name)
		}
		if got := Identify(text); got != nil {
			t.Errorf("%s: still reads as %q", name, got)
		}
	}
}

func TestTextKind(t *testing.T) {
	cases := map[string][2]bool{
		"LICENSE":             {true, false},
		"LICENSE.md":          {true, false},
		"LICENCE.txt":         {true, false},
		"LICENSE-MIT":         {true, false},
		"COPYING":             {true, false},
		"MIT-LICENSE":         {true, false},
		"LICENSES.txt":        {true, false},
		"PATENTS":             {true, false},
		"COPYRIGHT":           {true, false},
		"NOTICE":              {false, true},
		"NOTICE.txt":          {false, true},
		"license.go":          {false, false},
		"notice.js":           {false, false},
		"licenses.json":       {false, false},
		"README.md":           {false, false},
		"THIRD-PARTY-LICENSE": {false, false},
	}
	for name, want := range cases {
		license, notice := textKind(name)
		if license != want[0] || notice != want[1] {
			t.Errorf("textKind(%q) = %v, %v; want %v", name, license, notice, want)
		}
	}
}

func TestNoticeLines(t *testing.T) {
	src := `/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2017-2023 WireGuard LLC. All Rights Reserved.
 */
package x

// The following is borrowed from elsewhere:
// Copyright (c) 2009,2014 Google Inc. All rights reserved.
// BSD licensed.

// Copyright 2018 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

 * (c) 2026 Short Form Author
// © 2020 Sign Form Author
// see section (c) 2026 for details
/*
Copyright 2014 The Block Authors.

Licensed under something.
*/

var s = "Copyright 2020 not a comment"
x := 1 /* inline */ // Copyright 2021 After Inline
// the above copyright notice shall be included
 * @license MIT
 * @license Modernizr 3.0.0pre (Custom Build) | MIT
`
	want := []string{
		"Copyright (C) 2017-2023 WireGuard LLC. All Rights Reserved.",
		"Copyright (c) 2009,2014 Google Inc. All rights reserved. BSD licensed.",
		"Copyright 2018 The Go Authors. All rights reserved.",
		"(c) 2026 Short Form Author",
		"© 2020 Sign Form Author",
		"Copyright 2014 The Block Authors.",
		"@license Modernizr 3.0.0pre (Custom Build) | MIT",
	}
	got := noticeLines(src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("noticeLines:\n got %q\nwant %q", got, want)
	}
}

func TestNewNoticesDropsWhatTheTextStates(t *testing.T) {
	got := newNotices(
		[]string{"Copyright (c) 2020 A", "Copyright (c) 2021 B", "Copyright (c) 2021  b"},
		[]string{mit("A")},
	)
	if len(got) != 1 || got[0] != "Copyright (c) 2021 B" {
		t.Fatalf("got %q", got)
	}
}

func TestPackageDir(t *testing.T) {
	// Paths as NPMComponents passes them: relative to web/.
	cases := map[string]string{
		"node_modules/lodash-es/isArray.js":             "node_modules/lodash-es",
		"node_modules/@vue/shared/dist/shared.js":       "node_modules/@vue/shared",
		"node_modules/a/node_modules/@s/b/lib/index.js": "node_modules/a/node_modules/@s/b",
		"packages/ui/node_modules/lodash-es/isArray.js": "packages/ui/node_modules/lodash-es",
		"src/main.ts":              "",
		"node_modules/lodash-es":   "",
		"node_modules/@vue/shared": "",
		"node_modules":             "",
	}
	for source, want := range cases {
		got, ok := packageDir(source)
		if got != want || ok != (want != "") {
			t.Errorf("packageDir(%q) = %q, %v; want %q", source, got, ok, want)
		}
	}
}

// A copy of a package inside a workspace is another copy: it is listed at
// its own version and license, not as the hoisted one of the same name.
func TestNPMComponentsReadsANestedCopyWhereItLies(t *testing.T) {
	w := newWeb(t)
	w.write("web/packages/ui/node_modules/direct/package.json", `{"name":"direct","version":"0.9.0","license":"BSD-3-Clause"}`)
	w.write("web/packages/ui/node_modules/direct/LICENSE", bsd3)
	w.write("maps/assets/app.js.map", `{"sources":[
		"../../web/node_modules/direct/index.js",
		"../../web/packages/ui/node_modules/direct/index.js",
		"../../web/node_modules/@in/ner/lib/a.js",
		"../../web/node_modules/nofile/dist/n.mjs"
	],"sourcesContent":["1","2","3","// Copyright (c) 2009 N\n"]}`)
	list, _, err := NPMComponents(w.build())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range list {
		if c.Name == "direct" {
			got = append(got, c.Version+" "+c.License)
		}
	}
	if strings.Join(got, ", ") != "0.9.0 BSD-3-Clause, 1.0.0 MIT" {
		t.Errorf("direct listed as %q", got)
	}
}

func sample() []Component {
	return []Component{
		{Kind: KindGo, Name: stdlibName, Version: "go1.0", License: "BSD-3-Clause", Texts: []string{bsd3}},
		{Kind: KindGo, Name: "example.com/a", Version: "v1.0.0", License: "MIT", Texts: []string{mit("A")}, Notices: []string{"Copyright 2019 Someone"}},
		{Kind: KindGo, Name: "example.com/b", Version: "v2.0.0", License: "BSD-3-Clause", Texts: []string{bsd3}},
		{Kind: KindNPM, Name: "@s/pkg", Version: "1.2.3", License: "MIT", Texts: []string{mit("S")}},
		{Kind: KindTool, Name: "tool", Version: "9.0.0", License: "MIT", Texts: []string{mit("T")}},
	}
}

func TestRenderListsEveryComponentAndEachTextOnce(t *testing.T) {
	list := sample()
	arches := []string{"amd64", "arm64"}
	data := Render(list, arches)
	if err := Verify(data, list, arches); err != nil {
		t.Fatalf("a freshly rendered file does not verify: %v", err)
	}
	if got := len(listedIDs(data)); got != len(list) {
		t.Fatalf("%d components listed, want %d", got, len(list))
	}
	if n := strings.Count(string(data), "Neither the name Example"); n != 1 {
		t.Fatalf("the shared license text is printed %d times, want once", n)
	}
	for _, want := range []string{"linux/amd64 and linux/arm64", "Copyright 2019 Someone", "License: BSD-3-Clause, text [1]"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("rendered file lacks %q", want)
		}
	}
}

func TestVerifyNamesWhatIsMissingStaleOrEdited(t *testing.T) {
	list := sample()
	arches := []string{"amd64"}
	data := string(Render(list, arches))

	// A component dropped from the file: the failure #63 is about.
	block := "example.com/b v2.0.0 (Go module)\n    License: BSD-3-Clause, text [1]\n\n"
	if !strings.Contains(data, block) {
		t.Fatal("test setup: the block to remove is not in the file")
	}
	err := Verify([]byte(strings.Replace(data, block, "", 1)), list, arches)
	if err == nil || !strings.Contains(err.Error(), "in the build but not listed: example.com/b v2.0.0") {
		t.Errorf("removed component: %v", err)
	}

	// The file still lists what the build no longer has.
	err = Verify([]byte(data), list[:4], arches)
	if err == nil || !strings.Contains(err.Error(), "listed but not in the build: tool 9.0.0") {
		t.Errorf("stale component: %v", err)
	}

	// Same components, a license text shortened by hand.
	edited := strings.Replace(data, "EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.", "", 1)
	if edited == data {
		t.Fatal("test setup: the sentence to cut is not in the file")
	}
	err = Verify([]byte(edited), list, arches)
	if err == nil || !strings.Contains(err.Error(), "differs") {
		t.Errorf("edited text: %v", err)
	}

	// A version bump that the file did not follow.
	bumped := sample()
	bumped[1].Version = "v1.0.1"
	if err := Verify([]byte(data), bumped, arches); err == nil {
		t.Error("a changed version passed")
	}
}

func TestUncovered(t *testing.T) {
	list := sample()
	if err := Uncovered([]string{"Copyright 2019 Someone", "Copyright (c) 2020 A"}, list); err != nil {
		t.Errorf("notices carried by a component were reported: %v", err)
	}
	err := Uncovered([]string{"Copyright 2001 Nobody Listed"}, list)
	if err == nil || !strings.Contains(err.Error(), "Nobody Listed") {
		t.Errorf("a notice no component carries passed: %v", err)
	}
}

// web is a panel build on disk small enough to read at a glance.
type web struct {
	t   *testing.T
	dir string
}

func (w web) write(rel, body string) {
	w.t.Helper()
	path := filepath.Join(w.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w web) remove(rel string) {
	w.t.Helper()
	if err := os.RemoveAll(filepath.Join(w.dir, filepath.FromSlash(rel))); err != nil {
		w.t.Fatal(err)
	}
}

func (w web) build() WebBuild {
	return WebBuild{
		Dir:    filepath.Join(w.dir, "web"),
		Maps:   filepath.Join(w.dir, "maps"),
		Bundle: filepath.Join(w.dir, "bundle"),
	}
}

func newWeb(t *testing.T) web {
	t.Helper()
	w := web{t, t.TempDir()}
	w.write("web/package.json", `{"name":"panel","version":"0.0.0","dependencies":{"direct":"1.0.0","shell":"3.0.0","nofile":"2.0.0"}}`)
	w.write("web/node_modules/direct/package.json", `{"name":"direct","version":"1.0.0","license":"MIT"}`)
	w.write("web/node_modules/direct/LICENSE", mit("Direct"))
	// "shell" has no code of its own in the bundle; what it depends on does.
	w.write("web/node_modules/shell/package.json", `{"name":"shell","version":"3.0.0","license":"MIT","dependencies":{"@in/ner":"0.1.0"}}`)
	w.write("web/node_modules/shell/LICENSE", mit("Shell"))
	w.write("web/node_modules/@in/ner/package.json", `{"name":"@in/ner","version":"0.1.0","license":"BSD-3-Clause"}`)
	w.write("web/node_modules/@in/ner/LICENSE.md", bsd3)
	w.write("web/node_modules/nofile/package.json", `{"name":"nofile","version":"2.0.0","license":"MIT"}`)
	// A build tool is installed and not imported: it must not be listed as a
	// bundled package, only as a tool.
	w.write("web/node_modules/vite/package.json", `{"name":"vite","version":"8.0.0","license":"MIT"}`)
	w.write("web/node_modules/vite/LICENSE.md", mit("Tool")+"\n\n# Licenses of bundled dependencies\n\n"+gpl+"\n")
	w.write("web/node_modules/rolldown/package.json", `{"name":"rolldown","version":"1.0.0","license":"MIT"}`)
	w.write("web/node_modules/rolldown/LICENSE", mit("Roll"))
	// What the tool's runtime derives from comes first; what it merely
	// bundles for itself follows and is none of the panel's business.
	w.write("web/node_modules/rolldown/THIRD-PARTY-LICENSE",
		mit("Ancestor One")+"\n\n---\n\n"+mit("Ancestor Two")+"\n\n---\n\nThe following MIT license applies to a helper:\n\n"+gpl+"\n")
	w.write("web/node_modules/@vitejs/plugin-vue/package.json", `{"name":"@vitejs/plugin-vue","version":"6.0.0","license":"MIT"}`)
	w.write("web/node_modules/@vitejs/plugin-vue/LICENSE", mit("Plugin"))

	w.write("bundle/index.html", "<div id=app>")
	w.write("bundle/assets/app.js", "document.createElement('link').relList")
	w.write("maps/assets/app.js", "document.createElement('link').relList")
	w.write("maps/assets/app.js.map", `{"sources":[
		"../../web/src/main.ts",
		"../../web/node_modules/direct/index.js",
		"../../web/node_modules/@in/ner/lib/a.js",
		"../../web/node_modules/nofile/dist/n.mjs"
	],"sourcesContent":[
		"import 'direct'",
		"// Copyright (c) 2020 Direct\nexport default 1",
		"export const a = 1",
		"// Copyright (c) 2009 No File Author\nexport const n = 1"
	]}`)
	return w
}

func TestNPMComponents(t *testing.T) {
	w := newWeb(t)
	list, own, err := NPMComponents(w.build())
	if err != nil {
		t.Fatal(err)
	}
	if len(own) != 0 {
		t.Errorf("own notices: %q", own)
	}
	var ids []string
	byName := map[string]Component{}
	for _, c := range list {
		ids = append(ids, c.ID()+" "+c.License)
		byName[c.Name] = c
	}
	want := []string{
		"@in/ner 0.1.0 (npm package) BSD-3-Clause",
		"direct 1.0.0 (npm package) MIT",
		"nofile 2.0.0 (npm package) MIT",
		"@vitejs/plugin-vue 6.0.0 (" + KindTool + ") MIT",
		"rolldown 1.0.0 (" + KindTool + ") MIT",
		"vite 8.0.0 (" + KindTool + ") MIT",
	}
	if strings.Join(ids, "\n") != strings.Join(want, "\n") {
		t.Fatalf("components:\n got %q\nwant %q", ids, want)
	}
	// No license file: the standard text, with the copyright from the source.
	nofile := byName["nofile"]
	if len(nofile.Texts) != 1 || nofile.Texts[0] != mitText || len(nofile.Notices) != 1 || nofile.Notices[0] != "Copyright (c) 2009 No File Author" {
		t.Errorf("nofile: texts %q, notices %q", nofile.Texts, nofile.Notices)
	}
	// The copyright already in the license file is not repeated.
	if n := byName["direct"].Notices; len(n) != 0 {
		t.Errorf("direct: notices %q", n)
	}
	// Only the tool's own license, not those of what the tool bundles.
	if text := byName["vite"].Texts[0]; strings.Contains(text, "GNU") || !strings.Contains(text, "Copyright (c) 2020 Tool") {
		t.Errorf("vite license text: %q", text)
	}
	// The polyfill is in the bundle, so the license of the code it was
	// adapted from comes with the tool that put it there.
	if texts := byName["vite"].Texts; len(texts) != 2 || !strings.Contains(texts[1], "es-module-shims") || !strings.Contains(texts[1], "Copyright (C) 2018-2021 Guy Bedford") {
		t.Errorf("vite texts: %q", texts)
	}
	// The tool's license and those of the code its runtime derives from.
	roll := strings.Join(byName["rolldown"].Texts, "\n")
	if len(byName["rolldown"].Texts) != 3 || strings.Contains(roll, "GNU") || strings.Contains(roll, "---") ||
		!strings.Contains(roll, "Ancestor One") || !strings.Contains(roll, "Ancestor Two") {
		t.Errorf("rolldown license texts: %q", byName["rolldown"].Texts)
	}
}

func TestAdaptedCodeOnlyWhenItsHelperIsInTheBundle(t *testing.T) {
	w := newWeb(t)
	// The word alone is not the polyfill: vite's preload helper has it too.
	w.write("bundle/assets/app.js", "const rel = 'modulepreload'")
	w.write("maps/assets/app.js", "const rel = 'modulepreload'")
	list, _, err := NPMComponents(w.build())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Name == "vite" && len(c.Texts) != 1 {
			t.Errorf("no polyfill in the bundle, vite texts: %q", c.Texts)
		}
	}
	// The license kept by hand has to be the license it claims to be.
	if got := strings.Join(Identify(esModuleShimsLicense), " AND "); got != "MIT" {
		t.Errorf("the es-module-shims license reads as %q", got)
	}
}

// A file such as PATENTS may add terms: it ships only when it is a text a
// person has read, and it does not make a license by itself.
func TestTermsFilesHaveToBeRead(t *testing.T) {
	w := newWeb(t)
	w.write("web/node_modules/direct/PATENTS", "If you sue anyone, every right granted to you ends.")
	_, _, err := NPMComponents(w.build())
	if err == nil || !strings.Contains(err.Error(), "direct 1.0.0 (npm package): a license text is not a plain") {
		t.Errorf("an unread PATENTS file: %v", err)
	}

	dir := t.TempDir()
	patents, err := os.ReadFile(filepath.Join(runtime.GOROOT(), "PATENTS"))
	if err != nil {
		t.Skipf("no PATENTS file in GOROOT: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "PATENTS"), patents, 0o644); err != nil {
		t.Fatal(err)
	}
	licenses, _, err := licenseTexts([]string{dir}, "")
	if err != nil || len(licenses) != 1 {
		t.Fatalf("licenseTexts: %v, %d texts", err, len(licenses))
	}
	c := Component{Kind: KindGo, Name: "example.com/a", Version: "v1.0.0"}
	if err := c.finish(licenses, nil, nil, ""); err == nil || !strings.Contains(err.Error(), "no license text found") {
		t.Errorf("a patent grant alone passed as a license: %v", err)
	}
}

// npm installs one version of a package twice when it cannot hoist it: the
// list has it once.
func TestNPMComponentsOneVersionInTwoDirectories(t *testing.T) {
	w := newWeb(t)
	w.write("web/node_modules/direct/node_modules/@in/ner/package.json", `{"name":"@in/ner","version":"0.1.0","license":"BSD-3-Clause"}`)
	w.write("web/node_modules/direct/node_modules/@in/ner/LICENSE.md", bsd3)
	w.write("maps/assets/app.js.map", `{"sources":[
		"../../web/node_modules/direct/index.js",
		"../../web/node_modules/direct/node_modules/@in/ner/lib/b.js",
		"../../web/node_modules/@in/ner/lib/a.js",
		"../../web/node_modules/nofile/dist/n.mjs"
	],"sourcesContent":["1","// Copyright (c) 2001 Nested Copy Author\n","3","// Copyright (c) 2009 N\n"]}`)
	list, _, err := NPMComponents(w.build())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range list {
		if c.Name == "@in/ner" {
			n++
			if len(c.Notices) != 1 || c.Notices[0] != "Copyright (c) 2001 Nested Copy Author" {
				t.Errorf("notices of both copies: %q", c.Notices)
			}
		}
	}
	if n != 1 {
		t.Errorf("@in/ner listed %d times", n)
	}
}

// Older versions of the tool ship only the licenses of what it derives
// from, with no list of bundled libraries after them: the file is read whole.
func TestDerivedLicensesWithoutTheBundledList(t *testing.T) {
	w := newWeb(t)
	w.write("web/node_modules/rolldown/THIRD-PARTY-LICENSE", mit("Ancestor One")+"\n\n---\n\n"+mit("Ancestor Two")+"\n")
	list, _, err := NPMComponents(w.build())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Name != "rolldown" {
			continue
		}
		all := strings.Join(c.Texts, "\n")
		if len(c.Texts) != 3 || !strings.Contains(all, "Ancestor One") || !strings.Contains(all, "Ancestor Two") {
			t.Errorf("rolldown license texts: %q", c.Texts)
		}
	}
}

func TestNPMComponentsRefuses(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(w web)
		want   string
	}{
		{"a bundle the maps do not describe", func(w web) {
			w.write("bundle/assets/app.js", "console.log(2)")
		}, "differs between the bundle and the source-map build"},
		{"a script without a map", func(w web) {
			w.write("bundle/assets/extra.js", "1")
		}, "has no source map"},
		{"an empty bundle", func(w web) {
			w.remove("bundle/assets")
		}, "no scripts in the bundle"},
		{"a script whose map is gone", func(w web) {
			w.remove("maps/assets/app.js.map")
		}, "has no source map"},
		{"a source outside the panel", func(w web) {
			w.write("maps/assets/app.js.map", `{"sources":["../../elsewhere/lib/x.js"],"sourcesContent":["1"]}`)
		}, "is outside"},
		{"a source under node_modules and in no package", func(w web) {
			w.write("maps/assets/app.js.map", `{"sources":["../../web/node_modules/stray.js"],"sourcesContent":["1"]}`)
		}, "is neither in a package under node_modules nor in"},
		{"a package's source that landed beside the panel's code", func(w web) {
			w.write("maps/assets/app.js.map", `{"sources":[
				"../../web/src/main.ts",
				"../../web/packages/components/button.ts",
				"../../web/node_modules/direct/index.js",
				"../../web/node_modules/@in/ner/lib/a.js",
				"../../web/node_modules/nofile/dist/n.mjs"
			],"sourcesContent":["1","2","3","4","// Copyright (c) 2009 N\n"]}`)
		}, "web/packages/components/button.ts is neither in a package under node_modules nor in"},
		{"a license file named like code is not a license", func(w web) {
			w.remove("web/node_modules/@in/ner/LICENSE.md")
			w.write("web/node_modules/@in/ner/license.js", bsd3)
		}, "@in/ner 0.1.0 (npm package): no license text found"},
		{"the tool's second license file grew a section of another kind", func(w web) {
			w.write("web/node_modules/rolldown/THIRD-PARTY-LICENSE",
				mit("Ancestor One")+"\n\n---\n\nThese licenses cover the libraries bundled into the tool:\n\n"+mit("Bundled")+"\n")
		}, "rolldown 1.0.0 (" + KindTool + "): a license text is not a plain MIT, BSD or Apache-2.0 text"},
		{"the tool's second license file is empty", func(w web) {
			w.write("web/node_modules/rolldown/THIRD-PARTY-LICENSE", "\n")
		}, "no license text at the top of"},
		{"the tool's second license file is gone", func(w web) {
			w.remove("web/node_modules/rolldown/THIRD-PARTY-LICENSE")
		}, "build tool rolldown"},
		{"an unreviewed license among those the tool derives from", func(w web) {
			w.write("web/node_modules/rolldown/THIRD-PARTY-LICENSE", gpl+"\n\n---\n\nThe following MIT license applies to a helper:\n")
		}, "is not a plain MIT, BSD or Apache-2.0 text"},
		{"a source without content", func(w web) {
			w.write("maps/assets/app.js.map", `{"sources":["../../web/node_modules/direct/index.js"],"sourcesContent":[null]}`)
		}, "no content for"},
		{"a license that differs from the package's claim", func(w web) {
			w.write("web/node_modules/direct/LICENSE", bsd3)
		}, `the package says "MIT", its license text reads as "BSD-3-Clause"`},
		{"a license nobody reviewed", func(w web) {
			w.write("web/node_modules/direct/LICENSE", gpl)
		}, "is not a plain MIT, BSD or Apache-2.0 text (sha256 "},
		{"a package with no license text and no notice", func(w web) {
			w.write("maps/assets/app.js.map", `{"sources":["../../web/node_modules/direct/index.js","../../web/node_modules/@in/ner/a.js","../../web/node_modules/nofile/n.mjs"],"sourcesContent":["1","2","3"]}`)
		}, "nofile 2.0.0 (npm package): no license text found"},
		{"a declared dependency with nothing in the bundle", func(w web) {
			w.write("maps/assets/app.js.map", `{"sources":["../../web/node_modules/direct/index.js","../../web/node_modules/nofile/n.mjs"],"sourcesContent":["1","// Copyright (c) 2009 N\n"]}`)
		}, "dependency shell is declared in package.json and nothing of it is in the bundle"},
		{"a missing build tool", func(w web) {
			w.remove("web/node_modules/rolldown")
		}, "build tool rolldown is not installed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWeb(t)
			tc.break_(w)
			_, _, err := NPMComponents(w.build())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// The real build of this repository. A new dependency whose license is not
// on the reviewed list, or that ships no license text, fails here - on the
// pull request that adds it, not at release time.
func TestGoComponentsOfThisRepository(t *testing.T) {
	// Without the "ui" tag: the tag only embeds the built panel and needs it
	// on disk; it brings in no module. The release tool lists with the tag.
	list, own, err := GoComponents(GoBuild{
		Dir: "../..", Package: "./cmd/veilbridged", Arches: []string{"amd64", "arm64"},
	})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Component{}
	for _, c := range list {
		byName[c.Name] = c
		if len(c.Texts) == 0 || c.Version == "" || c.License == "" {
			t.Errorf("%s: license %q, %d texts", c.ID(), c.License, len(c.Texts))
		}
		for _, id := range strings.Split(c.License, " AND ") {
			if !reviewed[id] {
				t.Errorf("%s: license %q is not on the reviewed list", c.ID(), id)
			}
		}
	}
	// Anchors: if these are gone, the listing broke, not the dependencies.
	for _, name := range []string{stdlibName, "golang.org/x/sys", "github.com/amnezia-vpn/amneziawg-go"} {
		if _, ok := byName[name]; !ok {
			t.Errorf("%s is not in the list of %d", name, len(list))
		}
	}
	if got := byName[stdlibName].Version; got != runtime.Version() {
		t.Errorf("standard library listed as %s, tests run on %s", got, runtime.Version())
	}
	// internal/awgnetstack is a copied file with its upstream header: the
	// header must be found, and the module it came from must carry it.
	found := false
	for _, n := range own {
		found = found || strings.Contains(n, "WireGuard LLC")
	}
	if !found {
		t.Errorf("the notice in internal/awgnetstack was not found among %q", own)
	}
	if err := Uncovered(own, list); err != nil {
		t.Error(err)
	}
}

// A module replaced by a local directory has no version and can hold
// anything: the list refuses it instead of naming the version it replaced.
func TestGoComponentsRefusesALocalReplace(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":         "module example.com/app\n\ngo 1.21\n\nrequire example.com/dep v1.2.3\n\nreplace example.com/dep => ./dep\n",
		"cmd/app/app.go": "package main\n\nimport \"example.com/dep\"\n\nfunc main() { dep.Do() }\n",
		"dep/go.mod":     "module example.com/dep\n\ngo 1.21\n",
		"dep/dep.go":     "package dep\n\nfunc Do() {}\n",
		"dep/LICENSE":    mit("Dep"),
	}
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, _, err := GoComponents(GoBuild{Dir: dir, Package: "./cmd/app", Arches: []string{"amd64"}})
	if err == nil || !strings.Contains(err.Error(), "module example.com/dep is replaced by the local directory ./dep") {
		t.Fatalf("got %v", err)
	}
}

func TestCompareBuild(t *testing.T) {
	list := []Component{
		{Kind: KindGo, Name: stdlibName, Version: "go1.2.3"},
		{Kind: KindGo, Name: "example.com/a", Version: "v1.0.0"},
		{Kind: KindGo, Name: "example.com/b", Version: "v2.0.0"},
		{Kind: KindGo, Name: "example.com/d => example.com/fork", Version: "v2.5.0"},
		// An npm package of the same name must not stand in for a module.
		{Kind: KindNPM, Name: "example.com/c", Version: "v3.0.0"},
	}
	a := &debug.Module{Path: "example.com/a", Version: "v1.0.0"}
	b := &debug.Module{Path: "example.com/b", Version: "v2.0.0"}
	cases := []struct {
		name string
		info debug.BuildInfo
		want string // "" = no problems
	}{
		{"the same modules", debug.BuildInfo{GoVersion: "go1.2.3", Deps: []*debug.Module{a, b}}, ""},
		{"fewer modules than listed (another CPU needs the rest)", debug.BuildInfo{GoVersion: "go1.2.3", Deps: []*debug.Module{a}}, ""},
		{"a module the list lacks", debug.BuildInfo{GoVersion: "go1.2.3", Deps: []*debug.Module{a, b, {Path: "example.com/c", Version: "v3.0.0"}}},
			"example.com/c v3.0.0 is in the binary and not in the notices"},
		{"another version", debug.BuildInfo{GoVersion: "go1.2.3", Deps: []*debug.Module{a, {Path: "example.com/b", Version: "v2.0.1"}}},
			"example.com/b is v2.0.1 in the binary, v2.0.0 in the notices"},
		{"a replaced module the list has under its own name only", debug.BuildInfo{GoVersion: "go1.2.3", Deps: []*debug.Module{a, {Path: "example.com/b", Version: "v2.0.0", Replace: &debug.Module{Path: "example.com/fork", Version: "v2.5.0"}}}},
			"example.com/b => example.com/fork v2.5.0 is in the binary and not in the notices"},
		{"a replaced module listed as replaced", debug.BuildInfo{GoVersion: "go1.2.3", Deps: []*debug.Module{a, b, {Path: "example.com/d", Version: "v1.0.0", Replace: &debug.Module{Path: "example.com/fork", Version: "v2.5.0"}}}}, ""},
		{"a replaced module listed at the replaced version", debug.BuildInfo{GoVersion: "go1.2.3", Deps: []*debug.Module{a, b, {Path: "example.com/d", Version: "v1.0.0", Replace: &debug.Module{Path: "example.com/fork", Version: "v2.6.0"}}}},
			"example.com/d => example.com/fork is v2.6.0 in the binary, v2.5.0 in the notices"},
		{"another toolchain", debug.BuildInfo{GoVersion: "go1.2.4", Deps: []*debug.Module{a, b}}, `built with go1.2.4, the notices list "go1.2.3"`},
		{"no modules recorded", debug.BuildInfo{GoVersion: "go1.2.3"}, "the binary records no modules"},
	}
	for _, tc := range cases {
		got := strings.Join(compareBuild(&tc.info, list), "; ")
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCheckBinaryReadsTheBinary(t *testing.T) {
	// The test binary itself is a Go binary with build information.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	list := []Component{{Kind: KindGo, Name: stdlibName, Version: "go0.0"}}
	err = CheckBinary(exe, list)
	if err == nil || !strings.Contains(err.Error(), "built with "+runtime.Version()) {
		t.Errorf("a binary built by another toolchain: %v", err)
	}
	if err := CheckBinary(filepath.Join(t.TempDir(), "absent"), list); err == nil {
		t.Error("a missing binary passed")
	}
}
