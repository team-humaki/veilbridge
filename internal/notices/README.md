# internal/notices

Builds `THIRD_PARTY_NOTICES`: the license texts and copyright notices of
everything compiled into `veilbridged`. The command is
[`cmd/notices`](../../cmd/notices); the release workflow runs it, puts the file
into the packages (`/usr/share/doc/veilbridge/`) and attaches it to the release.

The list is read from the build, not kept by hand. A hand-kept list falls
behind without anyone noticing, and a notice that is not shipped is the defect
this package exists to prevent.

## What is listed, and where it comes from

| Part of the binary | How the list is found |
| --- | --- |
| Go standard library | the toolchain that builds the binary (`go env GOVERSION`), its `LICENSE` |
| Go modules | `go list -deps -tags ui ./cmd/veilbridged` for each released CPU: only modules with a package in the build, not everything in `go.sum` |
| npm packages | the source maps of the panel build (`npm run build:maps`): only packages with code in the bundle. The dependency tree would also list the build tools |
| Build tools | `vite`, `rolldown` and `@vitejs/plugin-vue` add small helpers to every bundle; source maps do not name them, so they are named in `npm.go`. rolldown's helpers descend from esbuild and rollup, whose licenses it ships in a second file; those are listed with it |
| Code inside a helper | third-party code a build tool adapted into its helper, which neither the maps nor the tool's license files show: today the module preload polyfill, adapted from es-module-shims. Nothing can find such code by itself; it is a hand-kept table in `npm.go` (`adapted`), printed when the helper's marker is in the bundle |

For each component the file gives the license (read from the text, not from
what the package says about itself), every `LICENSE`, `COPYING`, `COPYRIGHT`,
`PATENTS` and `NOTICE` file, and the copyright lines from the comments of its compiled-in sources that the
license text does not already state. That last part is what carries the notice
of code a module copied from elsewhere, and of a module whose license file has
no copyright line.

## How a license text is recognised

A license file passes on its own only when it is one whole known license with
nothing inside or after it: the MIT text word for word, the BSD 2- or 3-clause
text with only the holder's name varying, the Apache License 2.0 by the
checksum of its fixed text. Above it there may be only a line naming the
license and copyright lines that read as a name: none of the words conditions
are made of, and no second sentence after a whole word. (A short form such as
"Inc." cannot be told from the end of a sentence, so this part is a
heuristic.) A familiar text with one more condition (the
JSON License, a Commons Clause on top, BSD with the advertising clause, a
restriction written after the copyright holder) is another license and does
not pass. The check errs towards refusing: a refused text costs one reading,
an accepted condition would ship unnoticed.

Real license files are not always that clean - gVisor's adds the licenses of
some of its files, lodash's says its documentation samples are CC0, vite's
opens with a heading of its own. Such a file
has to be read by a person, who records its SHA-256 in `readTexts` in
`license.go` with a line on what it says. A new version with the same file
passes; a changed file stops the build until it is read again. The error names
the checksum to record.

## What stops the build

- a license text that is neither a plain known license nor recorded as read,
  or a license outside the reviewed list in `license.go` (MIT, BSD-2-Clause,
  BSD-3-Clause, Apache-2.0);
- a component with no license text. The one exception is written down in
  `npm.go`: a package that says MIT, ships no license file and has its
  copyright in the bundled source gets the standard MIT text;
- a package whose own `license` field disagrees with its license text;
- source maps that do not describe the embedded bundle byte for byte, or a
  source in them that is neither inside a package under `node_modules` nor
  under `web/src`;
- a dependency declared in `web/package.json` with nothing of it, or of what
  it depends on, in the bundle (the reading of the maps broke, or the
  dependency is dead);
- a module recorded inside a built binary (`-binary`) that the list lacks, or
  lists at another version;
- a Go module replaced by a local directory: it has no version to list (one
  replaced by another module is listed as `original => replacement`);
- a copyright notice in this repository's own sources (a copied file, such as
  `internal/awgnetstack`) that no listed component carries;
- with `-check`: a notices file that is not exactly what the build produces.

`TestGoComponentsOfThisRepository` runs the Go half on every `go test`, so a
new module with an unreviewed license fails on the pull request that adds it.

## Limits

- Code that a dependency took from a third project and no longer credits is
  invisible to every check here. What is known is in the `adapted` table;
  finding the next one takes a person who recognises the code.
- License files are found by name: `LICENSE`, `LICENCE`, `LICENSES`,
  `COPYING`, `COPYRIGHT`, `PATENTS` and `NOTICE`, with a suffix or an
  extension, and `MIT-LICENSE`. A text under another name, in a `LICENSES/`
  directory or in a third-party notices file is not picked up; when it is the
  only license of a component the build stops, next to a recognised `LICENSE`
  it is left out.
- Only license files are judged (`LICENSE`, `COPYING`, `COPYRIGHT`, `PATENTS`).
  A `NOTICE` file is carried as it is, and a license named inside a source
  file (an SPDX line, "Licensed under ...") is not read: a module with an MIT
  license file and one file under other terms would pass.
- Stylesheets have no source maps: a package that contributes only CSS would
  not be found. Today all CSS in the bundle comes from Element Plus, which is
  listed for its code.
- For code that a module itself copied from another project, the file carries
  the copyright line found in the source, under the module that holds the code
  (for example "Copyright … Google Inc. All rights reserved. BSD licensed."
  inside huma, or the Plan 9 and Inferno copyrights in the Go runtime). A
  permission written out next to such a line in the source file is not
  copied. For most of them it is the MIT or BSD text, which the file has under
  other components with other names in it; the short permission of the Sun
  notice in the Go `math` package ("freely granted, provided that this notice
  is preserved") is carried as its copyright line only.
- Packages the binary only depends on at run time (`kmod-tun`, `nftables`)
  come from the OpenWrt feed and are not part of the binary; they are not
  listed here.
