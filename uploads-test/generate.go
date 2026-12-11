//go:build ignore

// Run from this directory: go run generate.go -write (or -check).
// Uses only the standard library and the application's existing imaging dependency.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/disintegration/imaging"
)

type spec struct {
	name, shape   string
	width, height int
}

var specs = []spec{
	{"5af2ee75-ba8e-450d-bfb9-28361ddf4876", "square", 600, 600},
	{"845f3c95-60d0-43f1-9ad7-25bb5e097116", "landscape", 720, 360},
	{"8a9d87de-3dc8-48dc-a672-53dc8479d6b8", "portrait", 360, 720},
	{"bd22b582-d0a9-490b-9c43-f8f6724dcc92", "transparency", 600, 400},
}

type entry struct {
	Filename string `json:"filename"`
	Shape    string `json:"shape"`
	Source   string `json:"source,omitempty"`
	MIME     string `json:"mime_type"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Bytes    int    `json:"bytes"`
	SHA256   string `json:"sha256"`
}

func main() {
	write := flag.Bool("write", false, "replace only the fixed synthetic fixture outputs")
	check := flag.Bool("check", false, "verify outputs without writing (default)")
	flag.Parse()
	if flag.NArg() != 0 || (*write && *check) {
		fail(errors.New("use -write or -check, without paths or extra arguments"))
	}
	dir, err := safeDirectory()
	if err != nil {
		fail(err)
	}
	outputs, err := generate()
	if err != nil {
		fail(err)
	}
	names := make([]string, 0, len(outputs))
	for name := range outputs {
		names = append(names, name)
	}
	sort.Strings(names)
	// Validate every target before the first replacement. Never follow output links.
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil && !os.IsNotExist(err) {
			fail(errors.New("cannot inspect fixed fixture target"))
		}
		if err == nil && !info.Mode().IsRegular() {
			fail(errors.New("fixture target must be a regular file, not a link or directory"))
		}
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if *write {
			if err := replace(path, outputs[name]); err != nil {
				fail(err)
			}
		} else {
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(data, outputs[name]) {
				fail(fmt.Errorf("fixture differs or is missing: %s", name))
			}
		}
	}
	if *write {
		fmt.Println("Generated 8 synthetic PNGs, manifest.json and SHA256SUMS")
	} else {
		fmt.Println("Verified 8 synthetic PNGs, manifest.json and SHA256SUMS")
	}
}

func safeDirectory() (string, error) {
	_, source, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(source) {
		return "", errors.New("absolute generator source path required; do not use -trimpath")
	}
	dir := filepath.Dir(source)
	cwd, err := os.Getwd()
	if err != nil || cwd != dir || filepath.Base(dir) != "uploads-test" {
		return "", errors.New("run only from the generator's uploads-test directory")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return "", errors.New("symlinked fixture directory refused")
	}
	root := filepath.Dir(dir)
	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !strings.HasPrefix(string(module), "module github.com/abhinavxd/libredesk\n") {
		return "", errors.New("expected repository module marker is missing")
	}
	compose, err := os.ReadFile(filepath.Join(root, "docker-compose.test.yml"))
	if err != nil || !strings.Contains(string(compose), "./uploads-test:/libredesk/uploads:rw") {
		return "", errors.New("expected test-only upload mount is missing")
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); err != nil {
		return "", errors.New("expected development checkout marker is missing")
	}
	return dir, nil
}

func generate() (map[string][]byte, error) {
	outputs := make(map[string][]byte)
	entries := make([]entry, 0, 8)
	for _, s := range specs {
		img := geometric(s)
		var original bytes.Buffer
		if err := imaging.Encode(&original, img, imaging.PNG); err != nil {
			return nil, err
		}
		outputs[s.name] = original.Bytes()
		entries = append(entries, describe(s.name, s.shape, "", img.Bounds(), original.Bytes()))
		// Same decode/resize/encode sequence as internal/image.CreateThumb:
		// width 150, proportional height, Lanczos, PNG. No old images are read.
		decoded, err := imaging.Decode(bytes.NewReader(original.Bytes()))
		if err != nil {
			return nil, err
		}
		thumb := imaging.Resize(decoded, 150, 0, imaging.Lanczos)
		var encoded bytes.Buffer
		if err := imaging.Encode(&encoded, thumb, imaging.PNG); err != nil {
			return nil, err
		}
		name := "thumb_" + s.name
		outputs[name] = encoded.Bytes()
		entries = append(entries, describe(name, s.shape, s.name, thumb.Bounds(), encoded.Bytes()))
	}
	manifest := struct {
		Version   int     `json:"version"`
		License   string  `json:"license"`
		Thumbnail string  `json:"thumbnail"`
		Files     []entry `json:"files"`
	}{1, "AGPL-3.0", "imaging.Resize(width=150,height=0,Lanczos); imaging.Encode(PNG)", entries}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	outputs["manifest.json"] = append(data, '\n')
	names := make([]string, 0, len(outputs))
	for name := range outputs {
		names = append(names, name)
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, name := range names {
		fmt.Fprintf(&sums, "%s  %s\n", digest(outputs[name]), name)
	}
	outputs["SHA256SUMS"] = []byte(sums.String())
	return outputs, nil
}

func geometric(s spec) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, s.width, s.height))
	if s.shape != "transparency" {
		draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{242, 245, 249, 255}), image.Point{}, draw.Src)
	}
	draw.Draw(img, image.Rect(s.width/8, s.height/8, s.width*5/8, s.height*5/8), image.NewUniform(color.NRGBA{35, 91, 173, 255}), image.Point{}, draw.Src)
	radius := min(s.width, s.height) / 5
	cx, cy := s.width*2/3, s.height*2/3
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) <= radius*radius {
				alpha := uint8(255)
				if s.shape == "transparency" {
					alpha = 128
				}
				img.SetNRGBA(x, y, color.NRGBA{229, 137, 42, alpha})
			}
		}
	}
	return img
}

func describe(name, shape, source string, bounds image.Rectangle, data []byte) entry {
	return entry{name, shape, source, "image/png", bounds.Dx(), bounds.Dy(), len(data), digest(data)}
}

func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".fixture-*")
	if err != nil {
		return errors.New("cannot create fixture staging file")
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0644); err != nil {
		f.Close()
		return errors.New("cannot set fixture permissions")
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return errors.New("cannot write synthetic fixture")
	}
	if err := f.Close(); err != nil {
		return errors.New("cannot close synthetic fixture")
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return errors.New("cannot replace fixed fixture output")
	}
	return nil
}

func fail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
