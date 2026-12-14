// Command notices writes THIRD_PARTY_NOTICES for a release build, or checks
// an existing one against the build. It is not part of the product.
//
//	cd web && npm run build && npm run build:maps && cd ..
//	go run ./cmd/notices -out dist/THIRD_PARTY_NOTICES
//	go run ./cmd/notices -check dist/THIRD_PARTY_NOTICES \
//	    -binary dist/veilbridged-linux-amd64 -binary dist/veilbridged-linux-arm64
//
// See internal/notices for what is listed and why.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/veilbridge-os/veilbridge/internal/notices"
)

type paths []string

func (p *paths) String() string     { return strings.Join(*p, ",") }
func (p *paths) Set(v string) error { *p = append(*p, v); return nil }

func main() {
	out := flag.String("out", "", "write the notices to this file")
	check := flag.String("check", "", "check this notices file against the build instead of writing one")
	maps := flag.String("maps", "dist/web-maps", "panel build with source maps (npm run build:maps)")
	bundle := flag.String("bundle", "internal/api/dist", "panel build embedded into the binary (npm run build)")
	arches := flag.String("arch", "amd64,arm64", "released linux CPUs")
	var binaries paths
	flag.Var(&binaries, "binary", "a built release binary to compare the list with (repeatable)")
	flag.Parse()

	if (*out == "") == (*check == "") {
		fmt.Fprintln(os.Stderr, "notices: give exactly one of -out and -check")
		os.Exit(2)
	}
	if err := run(*out, *check, *maps, *bundle, strings.Split(*arches, ","), binaries); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run(out, check, maps, bundle string, arches, binaries []string) error {
	goList, ownGo, err := notices.GoComponents(notices.GoBuild{
		Dir: ".", Package: "./cmd/veilbridged", Tags: "ui", Arches: arches,
	})
	if err != nil {
		return err
	}
	webList, ownWeb, err := notices.NPMComponents(notices.WebBuild{Dir: "web", Maps: maps, Bundle: bundle})
	if err != nil {
		return err
	}
	list := append(goList, webList...)
	if err := notices.Uncovered(append(ownGo, ownWeb...), list); err != nil {
		return err
	}
	for _, b := range binaries {
		if err := notices.CheckBinary(b, list); err != nil {
			return err
		}
	}

	if check != "" {
		data, err := os.ReadFile(check)
		if err != nil {
			return err
		}
		if err := notices.Verify(data, list, arches); err != nil {
			return fmt.Errorf("%s: %w", check, err)
		}
		fmt.Printf("%s: %d components, matches the build\n", check, len(list))
		return nil
	}

	data := notices.Render(list, arches)
	if err := notices.Verify(data, list, arches); err != nil {
		return fmt.Errorf("the generated file does not pass its own check: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d components (%d Go, %d in the web bundle), %d bytes\n",
		out, len(list), len(goList), len(webList), len(data))
	return nil
}
