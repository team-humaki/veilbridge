// Package notices builds THIRD_PARTY_NOTICES: the license texts and copyright
// notices of everything compiled into the veilbridged binary - the Go modules
// of each release build and the npm packages in the embedded web panel.
//
// The list is derived from the build, never kept by hand: a hand-kept list
// shrinks silently, and a notice that is not shipped is the defect this
// package exists to prevent. Anything it cannot account for is an error.
package notices

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
)

// reviewed lists the licenses checked for shipping inside one MIT binary:
// they ask for their notice to travel with copies and nothing more. Anything
// else stops the build until a person has read it and extended this list.
var reviewed = map[string]bool{
	"MIT":          true,
	"BSD-2-Clause": true,
	"BSD-3-Clause": true,
	"Apache-2.0":   true,
}

// readTexts are license files that are not one plain license text, read by a
// person once and recorded by the SHA-256 of their normalized content. A
// changed file is a new text and has to be read again.
var readTexts = map[string][]string{
	// gvisor: Apache-2.0, followed by "Some files carry the following
	// license": the MIT text and the BSD 3-clause text (Google Inc.).
	"25cc655cf44c8c2446bab7c97365d6f8fcda5d441c06f62f04d20906beb9524a": {"Apache-2.0", "BSD-3-Clause", "MIT"},
	// lodash-es: MIT; adds that documentation samples are CC0 and that
	// vendored files (none are in the package) keep their own licenses.
	"2314aa0e2bae2fcbc099b29c8815e26688cef6c2cf76226927a3f24f091f7114": {"MIT"},
	// rolldown: MIT; ends with a pointer to the licenses of the libraries
	// parts of it derive from.
	"93a675c915fd5846a0d9956bfc10cea9b2deeacf59074abf398f0fdcce10a19b": {"MIT"},
	// The PATENTS file of the Go project and of golang.org/x/*: Google's
	// patent grant on top of the BSD license. It ends for whoever sues over
	// patents in Go; it adds no condition on shipping the code.
	"2728f4d067c60d35428020435045d9a8340391082b792d9529fa52bfa4f40993": {},
	// vite, the part above "Licenses of bundled dependencies": MIT under
	// the lines "# Vite core license / Vite is released under the MIT
	// license:".
	"2adaba77251a1b1f9def19c3a79e91bda053f61678c32f847123e8fcf11e1ac8": {"MIT"},
	// normalize-wheel-es: BSD 3-clause (Facebook) under the heading
	// "BSD License / For FixedDataTable software".
	"d7fa3d74c4f8d2980a85e94c6d15a8d97cc12103f4f2ad20b830d7be452947b8": {"BSD-3-Clause"},
}

// mitText is the MIT permission notice without a copyright line. It is the
// template every MIT text is compared with, and the text printed for a
// package that names MIT as its license and carries its copyright in the
// source, but ships no license file.
const mitText = `Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`

// bullet is how the conditions of a BSD license are numbered, if at all.
const bullet = `(?:(?:[*•-]|\(?[0-9a-z]{1,2}[.)]) )?`

// bsdParty is who a BSD disclaimer speaks for.
const bsdParty = `the (?:copyright (?:holders?|owners?)|authors?|regents)(?: (?:and|or) contributors)?`

// bsdText matches the whole of a BSD license after its copyright lines. The
// third clause (the name of the holder) is the difference between the
// 3-clause and the 2-clause form; any other clause is another license.
var bsdText = regexp.MustCompile(`^redistribution and use in source and binary forms, with or without modification, are permitted provided that the following conditions are met: ` +
	bullet + `redistributions of source code must retain the above copyright notice, this list of conditions and the following disclaimer\. ` +
	bullet + `redistributions in binary form must reproduce the above copyright notice, this list of conditions and the following disclaimer in the documentation and/or other materials provided with the distribution\. ` +
	`(` + bullet + `neither the names? (?:of )?([a-z0-9 ,.&()'-]{1,80}?) nor the names of its contributors may be used to endorse or promote products derived from this software without specific prior written permission\. )?` +
	`this software is provided by ` + bsdParty + ` "as is" and any express or implied warranties, including, but not limited to, the implied warranties of merchantability and fitness for a particular purpose are disclaimed\. ` +
	`in no event shall ` + bsdParty + ` be liable for any direct, indirect, incidental, special, exemplary, or consequential damages \(including, but not limited to, procurement of substitute goods or services; loss of use, data, or profits; or business interruption\) however caused and on any theory of liability, whether in contract, strict liability, or tort \(including negligence or otherwise\) arising in any way out of the use of this software, even if advised of the possibility of such damage\.$`)

// The Apache License 2.0 is one fixed text from its title to "END OF TERMS
// AND CONDITIONS", optionally followed by the appendix on how to apply it.
const (
	apacheStart = "apache license version 2.0, january 2004 http://www.apache.org/licenses/ terms and conditions for use, reproduction, and distribution"
	apacheEnd   = "end of terms and conditions"
	// SHA-256 of the squashed text from apacheStart through apacheEnd.
	apacheSum = "95cef6332b35354c12f9d666ab9ff47002e6f7ef937924896882b2e0cdb7a0d6"
)

var apacheAppendix = regexp.MustCompile(`^appendix: how to apply the apache license to your work\. to apply the apache license to your work, attach the following boilerplate notice, with the fields enclosed by brackets "\[\]" replaced with your own identifying information\. \(don't include the brackets!\) the text should be enclosed in the appropriate comment syntax for the file format\. we also recommend that a file or class name and description of purpose be included on the same "printed page" as the copyright notice for easier identification within third-party archives\. copyright (.{1,80}?) licensed under the apache license, version 2\.0 \(the "license"\); you may not use this file except in compliance with the license\. you may obtain a copy of the license at http://www\.apache\.org/licenses/license-2\.0 unless required by applicable law or agreed to in writing, software distributed under the license is distributed on an "as is" basis, without warranties or conditions of any kind, either express or implied\. see the license for the specific language governing permissions and limitations under the license\.$`)

var (
	spaces = regexp.MustCompile(`\s+`)
	quotes = strings.NewReplacer("“", `"`, "”", `"`, "``", `"`, "''", `"`, "‘", "'", "’", "'")
)

// squash lower-cases s, collapses every run of whitespace and straightens
// typographic quotes, so that texts can be compared regardless of how they
// were wrapped and typeset.
func squash(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(quotes.Replace(strings.ToLower(s)), " "))
}

// sum is the SHA-256 a text is recorded under.
func sum(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// body names the license whose text s is, whole: nothing before, nothing
// inside and nothing after that the license itself does not say.
func body(s string) string {
	switch {
	case s == squash(mitText):
		return "MIT"
	case strings.HasPrefix(s, apacheStart):
		i := strings.Index(s, apacheEnd)
		if i < 0 || sum(s[:i+len(apacheEnd)]) != apacheSum {
			return ""
		}
		if rest := strings.TrimSpace(s[i+len(apacheEnd):]); rest != "" {
			if m := apacheAppendix.FindStringSubmatch(rest); m == nil || !isName(m[1]) {
				return ""
			}
		}
		return "Apache-2.0"
	}
	if m := bsdText.FindStringSubmatch(s); m != nil {
		switch {
		case m[1] == "":
			return "BSD-2-Clause"
		case isName(m[2]):
			return "BSD-3-Clause"
		}
	}
	return ""
}

// title matches a line that only names the license: "MIT License", "The MIT
// License (MIT)", "BSD 3-Clause License".
var title = regexp.MustCompile(`^(the )?(mit|bsd)( [23]-clause)? license( \(mit\))?$`)

// conditionWords do not occur in the name of a copyright holder, and do
// occur in a sentence that permits or forbids something.
var conditionWords = regexp.MustCompile(`\b(use[ds]?|using|may|must|shall|not|no|prohibited|forbidden|permitted|allowed|restricted|only|without|except|unless|provided|licen[sc]ed?|commercial|sell|sold|purposes?)\b`)

// sentenceEnd is a full stop after a whole word with more text behind it: a
// second sentence. "Inc.", "G." and other short forms inside a name are not.
var sentenceEnd = regexp.MustCompile(`[a-z0-9)\]]{5,}\. \S`)

// isName reports whether a squashed fragment reads as a name or a
// copyright statement and not as a condition: one short sentence, with
// "all rights reserved" allowed after it, and none of the words that
// conditions are made of. It errs towards "no": a refused text costs one
// reading by a person, an accepted condition ships unnoticed.
func isName(s string) bool {
	s = strings.TrimSuffix(strings.TrimSuffix(s, "all rights reserved."), "all rights reserved")
	return len(s) <= 160 && !conditionWords.MatchString(s) && !sentenceEnd.MatchString(s)
}

// preamble reports whether the lines above a license body are only titles
// and copyright lines. Anything else may be a condition, and is for a
// person to read.
func preamble(lines []string) bool {
	for _, l := range lines {
		l = squash(l)
		switch {
		case l == "", l == "all rights reserved.", title.MatchString(l):
		case strings.HasPrefix(l, "copyright ") || strings.HasPrefix(l, "(c) ") || strings.HasPrefix(l, "© "):
			if !isName(l) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Identify names the licenses a license file grants, or nothing when it is
// not a text this package can vouch for. It reads the text itself - a
// package's own claim about its license is checked against it, not trusted -
// and it accepts only a whole known license under its copyright lines: a
// familiar text with one more condition in it is another license.
func Identify(text string) []string {
	text = normalize(text)
	if ids, ok := readTexts[sum(text)]; ok {
		return ids
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		if id := body(squash(strings.Join(lines[i:], "\n"))); id != "" {
			if preamble(lines[:i]) {
				return []string{id}
			}
			return nil
		}
	}
	return nil
}

// licenseFile matches the names under which the terms of a component are
// shipped: LICENSE, LICENCE.md, LICENSES.txt, COPYING, LICENSE-MIT,
// MIT-LICENSE, and also PATENTS and COPYRIGHT, which may add terms of their
// own. Every such file has to be a text this package recognises or a person
// has read.
var licenseFile = regexp.MustCompile(`(?i)^((mit|bsd|apache)[._-])?(licen[sc]es?|copying|copyright|patents)([._-][a-z0-9._-]*)?$`)

// noticeFile matches an Apache-style NOTICE file, which has to travel too.
var noticeFile = regexp.MustCompile(`(?i)^notice([._-][a-z0-9._-]*)?$`)

// sourceFile matches names that are code, whatever they start with: a
// package may well have a license.go or a notice.js.
var sourceFile = regexp.MustCompile(`(?i)\.(go|s|c|h|js|mjs|cjs|ts|json|py|sh|css|html)$`)

// textKind says whether a file name is a license text, a NOTICE file or
// neither.
func textKind(name string) (license, notice bool) {
	if sourceFile.MatchString(name) {
		return false, false
	}
	return licenseFile.MatchString(name), noticeFile.MatchString(name)
}

// normalize makes a text comparable byte for byte: Unix line ends, no
// trailing blanks, no blank lines around it.
func normalize(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// notice finds a copyright statement or a license tag that carries more than
// a bare license name.
var notice = regexp.MustCompile(`(?i)(copyright\s*(\(c\)|©|\d{4})|^(\(c\)|©)\s*\d{4}|@license\s+\S+\s+\S)`)

// commentLead is what a comment line starts with in Go, JavaScript, CSS and
// assembly sources.
var commentLead = regexp.MustCompile(`^\s*(//+|/\*+|\*+|#+|;+)\s?`)

// licenseWord marks a short remark such as "BSD licensed." on the line under
// a copyright statement; it belongs to the notice.
var licenseWord = regexp.MustCompile(`(?i)\blicen[sc]ed?\b`)

// commentText returns the text of a comment line and whether it is one.
func commentText(line string) (string, bool) {
	if len(line) > 400 || !commentLead.MatchString(line) {
		return "", false
	}
	text := commentLead.ReplaceAllString(line, "")
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "*/"))
	return spaces.ReplaceAllString(text, " "), true
}

// noticeLines returns the copyright notices written in the comments of a
// source file, in order, without the comment markers. Inside a /* */ block
// every line is a comment, with or without a leading star.
func noticeLines(src string) []string {
	lines := strings.Split(src, "\n")
	texts := make([]string, len(lines))
	isComment := make([]bool, len(lines))
	inBlock := false
	for i, line := range lines {
		text, ok := commentText(line)
		if !ok && inBlock && len(line) <= 400 {
			text, ok = spaces.ReplaceAllString(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), "*/")), " "), true
		}
		texts[i], isComment[i] = text, ok
		if open, end := strings.LastIndex(line, "/*"), strings.LastIndex(line, "*/"); open > end {
			inBlock = true
		} else if end >= 0 {
			inBlock = false
		}
	}
	var out []string
	for i, text := range texts {
		if !isComment[i] || !notice.MatchString(text) {
			continue
		}
		if i+1 < len(lines) && isComment[i+1] {
			next := texts[i+1]
			if len(next) <= 40 && licenseWord.MatchString(next) && !notice.MatchString(next) {
				text += " " + next
			}
		}
		out = append(out, text)
	}
	return out
}

// newNotices keeps the notices that the license texts do not already state,
// each once, sorted.
func newNotices(lines []string, texts []string) []string {
	var have []string
	for _, t := range texts {
		have = append(have, squash(t))
	}
	seen := map[string]bool{}
	var out []string
next:
	for _, l := range lines {
		key := squash(l)
		if seen[key] {
			continue
		}
		seen[key] = true
		for _, h := range have {
			if strings.Contains(h, key) {
				continue next
			}
		}
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}
