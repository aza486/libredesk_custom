// CI-only inspection of the packed executable, without a local-filesystem fallback.
package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/knadh/stuffbin"
)

func main() {
	if len(os.Args) != 2 {
		panic("expected packed binary path")
	}
	packed, err := stuffbin.UnStuff(os.Args[1])
	if err != nil {
		panic("binary does not contain a valid stuffbin filesystem")
	}
	count := 0
	check := func(path string) error {
		original, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("missing build input: %s", path)
		}
		data, err := packed.Read("/" + filepath.ToSlash(path))
		if err != nil || !bytes.Equal(data, original) {
			return fmt.Errorf("missing or changed packed asset: %s", path)
		}
		count++
		return nil
	}
	for _, directory := range []string{"frontend/dist/main", "frontend/dist/widget", "i18n", "static"} {
		err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("unsafe or missing asset input")
			}
			if entry.IsDir() {
				return nil
			}
			return check(path)
		})
		if err != nil {
			panic(err)
		}
	}
	if err := check("schema.sql"); err != nil {
		panic(err)
	}
	for _, path := range []string{"/frontend/dist/main/index.html", "/frontend/dist/widget/index.html", "/static/public/logo.svg", "/static/widget.js", "/i18n/en-US.json", "/i18n/de-DE.json"} {
		if data, err := packed.Read(path); err != nil || len(data) == 0 {
			panic("required runtime entry asset is missing")
		}
	}
	for _, path := range packed.List() {
		if strings.Contains(path, "/docs/") {
			panic("documentation must not enter the runtime binary")
		}
	}
	fmt.Printf("Verified %d packed assets against build inputs, including main, widget, translations, templates and schema.\n", count)
}
