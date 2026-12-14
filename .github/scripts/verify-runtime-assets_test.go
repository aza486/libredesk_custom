package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/knadh/stuffbin"
)

func syntheticRuntimeInputs() fstest.MapFS {
	inputs := make(fstest.MapFS)
	for _, path := range []string{
		"frontend/dist/main/index.html",
		"frontend/dist/main/assets/synthetic.js",
		"frontend/dist/widget/index.html",
		"frontend/dist/widget/assets/synthetic.js",
		"static/public/logo.svg",
		"static/widget.js",
		"i18n/en-US.json",
		"i18n/de-DE.json",
		"static/email-templates/synthetic.html",
		"schema.sql",
	} {
		inputs[path] = &fstest.MapFile{Data: []byte("SYNTHETIC_ASSET: " + path), Mode: 0600}
	}
	for _, name := range []string{"article", "collection", "home", "layout", "notfound", "search"} {
		path := "static/public/web-templates/help/docs/" + name + ".html"
		inputs[path] = &fstest.MapFile{Data: []byte("SYNTHETIC_TEMPLATE: " + name), Mode: 0600}
	}
	return inputs
}

func packedRuntimeInputs(t *testing.T, inputs fstest.MapFS) stuffbin.FileSystem {
	t.Helper()
	packed, err := stuffbin.NewFS()
	if err != nil {
		t.Fatal(err)
	}
	for path, file := range inputs {
		info, err := fs.Stat(inputs, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := packed.Add(stuffbin.NewFile(path, info, file.Data)); err != nil {
			t.Fatal(err)
		}
	}
	return packed
}

func TestRuntimeAssetsAcceptHelpcenterDocs(t *testing.T) {
	inputs := syntheticRuntimeInputs()
	count, err := verifyRuntimeAssets(packedRuntimeInputs(t, inputs), inputs)
	if err != nil || count != len(inputs) {
		t.Fatalf("expected all %d assets including six Helpcenter templates, got count=%d err=%v", len(inputs), count, err)
	}
}

func TestRuntimeAssetsRejectUnexpectedFiles(t *testing.T) {
	for _, path := range []string{
		"docs/INTERNAL.md",
		"/docs/INTERNAL.md",
		"/docs/nested/INTERNAL.md",
		"/docs",
		"/docs-backup/INTERNAL.md",
		"/unexpected.txt",
		"/frontend/dist/extra.js",
		"/frontend/dist/main/extra.js",
		"/static/public/web-templates/help/docs/extra.html",
		"/i18n/extra.json",
	} {
		t.Run(path, func(t *testing.T) {
			inputs := syntheticRuntimeInputs()
			packed := packedRuntimeInputs(t, inputs)
			info, err := fs.Stat(inputs, "schema.sql")
			if err != nil {
				t.Fatal(err)
			}
			if err := packed.Add(stuffbin.NewFile(path, info, []byte("SYNTHETIC_UNEXPECTED"))); err != nil {
				t.Fatal(err)
			}
			want := "unexpected packed asset outside build inputs"
			if path == "/docs" || strings.HasPrefix("/"+strings.TrimPrefix(path, "/"), "/docs/") {
				want = "documentation must not enter the runtime binary"
			}
			if _, err := verifyRuntimeAssets(packed, inputs); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q, got %v", want, err)
			}
		})
	}
}

func TestRuntimeAssetsRejectMissingOrChangedFiles(t *testing.T) {
	for _, path := range []string{
		"frontend/dist/main/index.html",
		"static/public/web-templates/help/docs/article.html",
		"static/email-templates/synthetic.html",
		"i18n/en-US.json",
		"schema.sql",
	} {
		for _, changed := range []bool{false, true} {
			name := "missing/"
			if changed {
				name = "changed/"
			}
			t.Run(name+path, func(t *testing.T) {
				inputs := syntheticRuntimeInputs()
				packed := packedRuntimeInputs(t, inputs)
				if err := packed.Delete(path); err != nil {
					t.Fatal(err)
				}
				if changed {
					info, err := fs.Stat(inputs, path)
					if err != nil {
						t.Fatal(err)
					}
					if err := packed.Add(stuffbin.NewFile(path, info, []byte("SYNTHETIC_CHANGED"))); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := verifyRuntimeAssets(packed, inputs); err == nil || !strings.Contains(err.Error(), "missing or changed packed asset") {
					t.Fatalf("expected missing/changed failure without source fallback, got %v", err)
				}
			})
		}
	}
}

func TestRuntimeAssetsRequireEntryFiles(t *testing.T) {
	for _, path := range []string{
		"frontend/dist/main/index.html",
		"frontend/dist/widget/index.html",
		"static/public/logo.svg",
		"static/widget.js",
		"i18n/en-US.json",
		"i18n/de-DE.json",
	} {
		for _, empty := range []bool{false, true} {
			name := "absent-from-both/"
			if empty {
				name = "empty-in-both/"
			}
			t.Run(name+path, func(t *testing.T) {
				inputs := syntheticRuntimeInputs()
				if empty {
					inputs[path].Data = nil
				} else {
					delete(inputs, path)
				}
				if _, err := verifyRuntimeAssets(packedRuntimeInputs(t, inputs), inputs); err == nil || !strings.Contains(err.Error(), "required runtime entry asset is missing") {
					t.Fatalf("required entry asset must be present and nonempty even when inputs match, got %v", err)
				}
			})
		}
	}
}

func TestRuntimeAssetsRejectUnsafeOrMissingInputs(t *testing.T) {
	for _, name := range []string{"missing-directory", "missing-schema", "symlink", "named-pipe"} {
		t.Run(name, func(t *testing.T) {
			inputs := syntheticRuntimeInputs()
			packed := packedRuntimeInputs(t, inputs)
			switch name {
			case "missing-directory":
				delete(inputs, "frontend/dist/widget/index.html")
				delete(inputs, "frontend/dist/widget/assets/synthetic.js")
			case "missing-schema":
				delete(inputs, "schema.sql")
			case "symlink":
				inputs["static/synthetic-link"] = &fstest.MapFile{Mode: fs.ModeSymlink | 0600}
			case "named-pipe":
				inputs["static/synthetic-pipe"] = &fstest.MapFile{Mode: fs.ModeNamedPipe | 0600}
			}
			if _, err := verifyRuntimeAssets(packed, inputs); err == nil {
				t.Fatal("unsafe or missing build input must fail")
			}
		})
	}
}

func TestStuffbin130PackedPathContract(t *testing.T) {
	inputs := syntheticRuntimeInputs()
	dir := t.TempDir()
	var expected []string
	for path, file := range inputs {
		source := filepath.Join(dir, "inputs", filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, file.Data, 0600); err != nil {
			t.Fatal(err)
		}
		expected = append(expected, "/"+path)
	}
	// Stuffbin accepts an arbitrary prefix; no executable is built or started.
	prefix := filepath.Join(dir, "synthetic-prefix")
	if err := os.WriteFile(prefix, []byte("SYNTHETIC_NOT_AN_EXECUTABLE"), 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "synthetic-packed")
	// Match the Makefile's relative STATIC inputs and the CLI's default root.
	t.Chdir(filepath.Join(dir, "inputs"))
	if _, _, err := stuffbin.Stuff(prefix, output, "/", "frontend/dist", "i18n", "schema.sql", "static"); err != nil {
		t.Fatal(err)
	}
	packed, err := stuffbin.UnStuff(output)
	if err != nil {
		t.Fatal(err)
	}
	actual := packed.List()
	sort.Strings(actual)
	sort.Strings(expected)
	if strings.Join(actual, "\n") != strings.Join(expected, "\n") {
		t.Fatal("Stuffbin must expose the exact absolute slash-separated asset paths")
	}
	count, err := verifyRuntimeAssets(packed, os.DirFS(filepath.Join(dir, "inputs")))
	if err != nil || count != len(inputs) {
		t.Fatalf("Stuff/UnStuff roundtrip failed verification: count=%d err=%v", count, err)
	}
}
