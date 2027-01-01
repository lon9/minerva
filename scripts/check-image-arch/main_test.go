package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// elfHeader is the smallest 64-bit little-endian ELF file of the given machine.
func elfHeader(machine elf.Machine) []byte {
	h := make([]byte, 64)
	copy(h, "\x7fELF")
	h[4], h[5], h[6] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)
	binary.LittleEndian.PutUint16(h[16:], uint16(elf.ET_EXEC))
	binary.LittleEndian.PutUint16(h[18:], uint16(machine))
	binary.LittleEndian.PutUint32(h[20:], uint32(elf.EV_CURRENT))
	binary.LittleEndian.PutUint16(h[52:], 64)
	return h
}

type layout struct{ blobs map[string][]byte }

func (l layout) add(b []byte) map[string]any {
	sum := sha256.Sum256(b)
	digest := hex.EncodeToString(sum[:])
	l.blobs["blobs/sha256/"+digest] = b
	return map[string]any{"digest": "sha256:" + digest, "size": len(b)}
}

func (l layout) addJSON(t *testing.T, mediaType string, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	d := l.add(b)
	d["mediaType"] = mediaType
	return d
}

func layerWith(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write(content)
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

type image struct {
	arch   string
	binary []byte
}

// writeArchive writes an OCI layout tar shaped like buildx's: index.json points
// to an image index that lists one manifest per image.
func writeArchive(t *testing.T, images ...image) string {
	t.Helper()
	l := layout{blobs: map[string][]byte{}}
	var manifests []any
	for _, img := range images {
		config := l.addJSON(t, "application/vnd.oci.image.config.v1+json", map[string]any{"os": "linux", "architecture": img.arch})
		layer := l.add(layerWith(t, "service", img.binary))
		layer["mediaType"] = "application/vnd.oci.image.layer.v1.tar+gzip"
		m := l.addJSON(t, mediaTypeManifest, map[string]any{"schemaVersion": 2, "config": config, "layers": []any{layer}})
		m["platform"] = map[string]any{"os": "linux", "architecture": img.arch}
		manifests = append(manifests, m)
	}
	index := l.addJSON(t, mediaTypeIndex, map[string]any{"schemaVersion": 2, "manifests": manifests})
	top, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": []any{index}})
	l.blobs["index.json"] = top
	return writeTar(t, l)
}

func writeTar(t *testing.T, l layout) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "image.tar")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tw := tar.NewWriter(f)
	for name, b := range l.blobs {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(b)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

var both = []string{"linux/amd64", "linux/arm64"}

func goodImages() []image {
	return []image{{"amd64", elfHeader(elf.EM_X86_64)}, {"arm64", elfHeader(elf.EM_AARCH64)}}
}

func TestCheck_acceptsAManifestListWhoseBinariesMatchTheirPlatform(t *testing.T) {
	if err := check(writeArchive(t, goodImages()...), both, "/service"); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestCheck_reportsTheProblem(t *testing.T) {
	for name, tc := range map[string]struct {
		images []image
		binary string
		want   string
	}{
		"a platform is missing": {goodImages()[:1], "/service", "no manifest for linux/arm64"},
		"an amd64 binary in the arm64 image": {
			[]image{goodImages()[0], {"arm64", elfHeader(elf.EM_X86_64)}}, "/service", "linux/arm64: /service is built for EM_X86_64",
		},
		"the binary is missing":         {goodImages(), "/other", "linux/amd64: /other is not in the image"},
		"the file is not an ELF binary": {[]image{{"amd64", []byte("#!/bin/sh\n")}, goodImages()[1]}, "/service", "not an ELF binary"},
	} {
		t.Run(name, func(t *testing.T) {
			err := check(writeArchive(t, tc.images...), both, tc.binary)

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// A single-platform archive names no platform in index.json, and a layer may be
// an uncompressed tar.
func TestCheck_readsASinglePlatformArchiveWithAnUncompressedLayer(t *testing.T) {
	l := layout{blobs: map[string][]byte{}}
	config := l.addJSON(t, "application/vnd.oci.image.config.v1+json", map[string]any{"os": "linux", "architecture": "arm64"})
	zr, err := gzip.NewReader(bytes.NewReader(layerWith(t, "service", elfHeader(elf.EM_AARCH64))))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	layer := l.add(plain)
	layer["mediaType"] = "application/vnd.oci.image.layer.v1.tar"
	manifest := l.addJSON(t, mediaTypeManifest, map[string]any{"schemaVersion": 2, "config": config, "layers": []any{layer}})
	top, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": []any{manifest}})
	l.blobs["index.json"] = top

	if err := check(writeTar(t, l), []string{"linux/arm64"}, "/service"); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestCheck_rejectsUnusableInput(t *testing.T) {
	notTar := filepath.Join(t.TempDir(), "not-a-tar")
	if err := os.WriteFile(notTar, []byte(strings.Repeat("x", 1024)), 0o600); err != nil {
		t.Fatal(err)
	}
	zstd := layout{blobs: map[string][]byte{}}
	config := zstd.addJSON(t, "application/vnd.oci.image.config.v1+json", map[string]any{"os": "linux", "architecture": "amd64"})
	layer := zstd.add([]byte("zstd"))
	layer["mediaType"] = "application/vnd.oci.image.layer.v1.tar+zstd"
	manifest := zstd.addJSON(t, mediaTypeManifest, map[string]any{"config": config, "layers": []any{layer}})
	top, _ := json.Marshal(map[string]any{"manifests": []any{manifest}})
	zstd.blobs["index.json"] = top

	for name, tc := range map[string]struct {
		file      string
		platforms []string
		want      string
	}{
		"unsupported platform":     {writeArchive(t, goodImages()...), []string{"linux/riscv64"}, "unsupported platform"},
		"no index.json":            {writeTar(t, layout{blobs: map[string][]byte{}}), both, "index.json"},
		"a missing file":           {filepath.Join(t.TempDir(), "absent.tar"), both, "no such file"},
		"not a tar":                {notTar, both, "read "},
		"a zstd layer":             {writeTar(t, zstd), []string{"linux/amd64"}, "unsupported media type"},
		"a blob is not in the tar": {writeTar(t, layout{blobs: map[string][]byte{"index.json": []byte(`{"manifests":[{"mediaType":"` + mediaTypeIndex + `","digest":"sha256:00"}]}`)}}), both, "is not in the archive"},
	} {
		t.Run(name, func(t *testing.T) {
			err := check(tc.file, tc.platforms, "/service")

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestCheck_withoutABinaryChecksThePlatformsOnly(t *testing.T) {
	path := writeArchive(t, image{"amd64", []byte("x")}, image{"arm64", []byte("y")})

	if err := check(path, both, ""); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestRun_exitStatusReportsTheWorstArchive(t *testing.T) {
	good := writeArchive(t, goodImages()...)
	bad := writeArchive(t, goodImages()[:1]...)
	for name, tc := range map[string]struct {
		args []string
		want int
	}{
		"no archive":                {nil, 2},
		"unknown flag":              {[]string{"-nope"}, 2},
		"every archive passes":      {[]string{"-binary", "/service", good}, 0},
		"one of two archives fails": {[]string{bad, good}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			if got := run(tc.args, io.Discard, io.Discard); got != tc.want {
				t.Fatalf("run(%v) = %d, want %d", tc.args, got, tc.want)
			}
		})
	}
}
