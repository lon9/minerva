// Command check-image-arch verifies a multi-arch image without running it
// (ADR-0144): an OCI archive, as `docker buildx build --output type=oci`
// writes it, must list a manifest for every wanted platform, and the named
// binary in each must be compiled for that platform.
//
//	go run ./scripts/check-image-arch -binary /service tmp/oci/iam-admin.tar
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"debug/elf"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

const (
	mediaTypeIndex    = "application/vnd.oci.image.index.v1+json"
	mediaTypeManifest = "application/vnd.oci.image.manifest.v1+json"
)

var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

type platform struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
}

func (p platform) String() string { return p.OS + "/" + p.Architecture }

type descriptor struct {
	MediaType string    `json:"mediaType"`
	Digest    string    `json:"digest"`
	Platform  *platform `json:"platform"`
}

// document is the union of the fields read from an index and a manifest.
type document struct {
	Manifests []descriptor `json:"manifests"`
	Config    descriptor   `json:"config"`
	Layers    []descriptor `json:"layers"`
}

// archive holds an OCI layout's files by name. The images checked here are tens
// of megabytes, so reading them whole is fine.
type archive map[string][]byte

func readArchive(file string) (archive, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	files := archive{}
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", file, err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if files[path.Clean(h.Name)], err = io.ReadAll(tr); err != nil {
			return nil, fmt.Errorf("read %s: %s: %w", file, h.Name, err)
		}
	}
}

func (a archive) blob(digest string) ([]byte, error) {
	b, ok := a["blobs/"+strings.Replace(digest, ":", "/", 1)]
	if !ok {
		return nil, fmt.Errorf("blob %s is not in the archive", digest)
	}
	return b, nil
}

func (a archive) json(digest string, v any) error {
	b, err := a.blob(digest)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// manifests returns the image manifests by platform, following nested indexes.
// Attestation entries (platform unknown/unknown) are listed under that name and
// never asked for.
func (a archive) manifests(list []descriptor, out map[string]descriptor) error {
	for _, d := range list {
		switch {
		case d.MediaType == mediaTypeIndex:
			var index document
			if err := a.json(d.Digest, &index); err != nil {
				return err
			}
			if err := a.manifests(index.Manifests, out); err != nil {
				return err
			}
		case d.Platform != nil:
			out[d.Platform.String()] = d
		default:
			// A single-platform archive names no platform here; read the config.
			var m document
			var p platform
			if err := a.json(d.Digest, &m); err != nil {
				return err
			}
			if err := a.json(m.Config.Digest, &p); err != nil {
				return err
			}
			out[p.String()] = d
		}
	}
	return nil
}

// findFile returns the content of name in the image's topmost layer that has it.
// Whiteouts are not applied: a build that deletes the binary is not a case here.
func (a archive) findFile(layers []descriptor, name string) ([]byte, error) {
	want := strings.TrimPrefix(name, "/")
	for i := len(layers) - 1; i >= 0; i-- {
		content, err := a.findInLayer(layers[i], want)
		if err != nil || content != nil {
			return content, err
		}
	}
	return nil, nil
}

func (a archive) findInLayer(layer descriptor, want string) ([]byte, error) {
	b, err := a.blob(layer.Digest)
	if err != nil {
		return nil, err
	}
	var r io.Reader = bufio.NewReader(bytes.NewReader(b))
	if strings.HasSuffix(layer.MediaType, "gzip") {
		if r, err = gzip.NewReader(r); err != nil {
			return nil, fmt.Errorf("layer %s: %w", layer.Digest, err)
		}
	} else if !strings.HasSuffix(layer.MediaType, ".tar") {
		return nil, fmt.Errorf("layer %s: unsupported media type %q", layer.Digest, layer.MediaType)
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("layer %s: %w", layer.Digest, err)
		}
		if h.Typeflag == tar.TypeReg && strings.TrimPrefix(path.Clean(h.Name), "/") == want {
			return io.ReadAll(tr)
		}
	}
}

func (a archive) checkImage(d descriptor, arch, binary string) error {
	var m document
	if err := a.json(d.Digest, &m); err != nil {
		return err
	}
	var config platform
	if err := a.json(m.Config.Digest, &config); err != nil {
		return err
	}
	if config.Architecture != arch {
		return fmt.Errorf("the image config says %s", config.Architecture)
	}
	if binary == "" {
		return nil
	}
	content, err := a.findFile(m.Layers, binary)
	if err != nil {
		return err
	}
	if content == nil {
		return fmt.Errorf("%s is not in the image", binary)
	}
	f, err := elf.NewFile(bytes.NewReader(content))
	if err != nil {
		return fmt.Errorf("%s is not an ELF binary: %w", binary, err)
	}
	if f.Machine != machines[arch] {
		return fmt.Errorf("%s is built for %s", binary, f.Machine)
	}
	return nil
}

// check verifies every wanted "linux/<arch>" platform of the archive. binary
// empty checks the manifests and image configs only.
func check(file string, platforms []string, binary string) error {
	a, err := readArchive(file)
	if err != nil {
		return err
	}
	var top document
	if err := json.Unmarshal(a["index.json"], &top); err != nil {
		return fmt.Errorf("%s: index.json: %w", file, err)
	}
	found := map[string]descriptor{}
	if err := a.manifests(top.Manifests, found); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	var problems []error
	for _, want := range platforms {
		arch := strings.TrimPrefix(want, "linux/")
		if _, ok := machines[arch]; !ok {
			return fmt.Errorf("unsupported platform %q", want)
		}
		d, ok := found[want]
		if !ok {
			problems = append(problems, fmt.Errorf("no manifest for %s", want))
			continue
		}
		if err := a.checkImage(d, arch, binary); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", want, err))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}

// run checks every archive named in args and returns the exit status.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("check-image-arch", flag.ContinueOnError)
	flags.SetOutput(stderr)
	platforms := flags.String("platforms", "linux/amd64,linux/arm64", "comma-separated platforms the archive must hold")
	binary := flags.String("binary", "", "absolute path of an ELF binary each image must have built for its platform")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: check-image-arch [-platforms list] [-binary path] <oci archive>...")
		return 2
	}
	status := 0
	for _, file := range flags.Args() {
		if err := check(file, strings.Split(*platforms, ","), *binary); err != nil {
			fmt.Fprintln(stderr, "check-image-arch:", err)
			status = 1
			continue
		}
		fmt.Fprintf(stdout, "check-image-arch: %s ok (%s)\n", file, *platforms)
	}
	return status
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
