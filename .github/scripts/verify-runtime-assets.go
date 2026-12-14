// CI-only inspection of the packed executable, without a local-filesystem fallback.
package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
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
	count, err := verifyRuntimeAssets(packed, os.DirFS("."))
	if err != nil {
		panic(err)
	}
	fmt.Printf("Verified %d packed assets against build inputs, including main, widget, translations, templates and schema.\n", count)
}

type runtimeAssets interface {
	Read(string) ([]byte, error)
	List() []string
}

func verifyRuntimeAssets(packed runtimeAssets, inputs fs.FS) (int, error) {
	count := 0
	expected := make(map[string]struct{})
	check := func(path string) error {
		original, err := fs.ReadFile(inputs, path)
		if err != nil {
			return fmt.Errorf("missing build input: %s", path)
		}
		// Stuffbin v1.3.0 mounts files at absolute slash-separated paths.
		packedPath := "/" + path
		data, err := packed.Read(packedPath)
		if err != nil || !bytes.Equal(data, original) {
			return fmt.Errorf("missing or changed packed asset: %s", path)
		}
		expected[packedPath] = struct{}{}
		count++
		return nil
	}
	for _, directory := range []string{"frontend/dist/main", "frontend/dist/widget", "i18n", "static"} {
		err := fs.WalkDir(inputs, directory, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("unsafe or missing asset input")
			}
			if entry.IsDir() {
				return nil
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("unsafe or missing asset input")
			}
			return check(path)
		})
		if err != nil {
			return 0, err
		}
	}
	if err := check("schema.sql"); err != nil {
		return 0, err
	}
	for _, path := range []string{"/frontend/dist/main/index.html", "/frontend/dist/widget/index.html", "/static/public/logo.svg", "/static/widget.js", "/i18n/en-US.json", "/i18n/de-DE.json"} {
		if data, err := packed.Read(path); err != nil || len(data) == 0 {
			return 0, fmt.Errorf("required runtime entry asset is missing")
		}
	}
	for _, path := range packed.List() {
		if path == "/docs" || strings.HasPrefix(path, "/docs/") {
			return 0, fmt.Errorf("documentation must not enter the runtime binary")
		}
		// Exact membership also rejects extra files inside otherwise allowed roots.
		if _, ok := expected[path]; !ok {
			return 0, fmt.Errorf("unexpected packed asset outside build inputs")
		}
	}
	return count, nil
}
