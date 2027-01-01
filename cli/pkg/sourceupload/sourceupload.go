// Package sourceupload packs a local directory and uploads it as a build source
// (ADR-0164).
package sourceupload

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
)

// The server's limits; checking here only saves the round trip.
const (
	maxBytes         = 64 << 20
	maxUnpackedBytes = 512 << 20
	uploadTimeout    = 10 * time.Minute
)

// Creator is the part of the Build client Upload needs.
type Creator interface {
	CreateSourceUpload(ctx context.Context, req *buildv1.CreateSourceUploadRequest) (*buildv1.SourceUpload, error)
}

// skip reports what is never uploaded: repository data, dependencies the build installs, and
// env files, which usually hold secrets and would end up in the image.
func skip(d fs.DirEntry) bool {
	name := d.Name()
	if d.IsDir() {
		return name == ".git" || name == "node_modules"
	}
	return name == ".env" || strings.HasPrefix(name, ".env.")
}

// Pack returns dir as a .tar.gz. A symlink is an error rather than a silent skip or a followed
// link, so a file outside dir can never be uploaded by accident.
func Pack(dir string) ([]byte, error) {
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	files, unpacked := 0, int64(0)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		if skip(d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file (symlinks and special files cannot be uploaded)", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if unpacked += info.Size(); unpacked > maxUnpackedBytes {
			return fmt.Errorf("the files exceed %d MiB in total", maxUnpackedBytes>>20)
		}
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Name: filepath.ToSlash(rel), Mode: mode, Size: int64(len(content))}); err != nil {
			return err
		}
		if _, err := tw.Write(content); err != nil {
			return err
		}
		files++
		if out.Len() > maxBytes {
			return fmt.Errorf("the upload exceeds %d MiB compressed", maxBytes>>20)
		}
		return nil
	})
	if err = errors.Join(err, tw.Close(), zw.Close()); err != nil {
		return nil, fmt.Errorf("pack %s: %w", dir, err)
	}
	if files == 0 {
		return nil, fmt.Errorf("pack %s: no files to upload", dir)
	}
	if out.Len() > maxBytes {
		return nil, fmt.Errorf("pack %s: the upload exceeds %d MiB compressed", dir, maxBytes>>20)
	}
	return out.Bytes(), nil
}

// Upload packs dir, uploads it for projectID and returns the reference to build it by.
func Upload(ctx context.Context, c Creator, projectID, dir string) (string, error) {
	data, err := Pack(dir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	upload, err := c.CreateSourceUpload(ctx, &buildv1.CreateSourceUploadRequest{
		ProjectId: projectID, SizeBytes: int64(len(data)), Sha256: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		return "", fmt.Errorf("create source upload: %w", err)
	}
	if err := put(ctx, upload.GetUploadUrl(), data); err != nil {
		return "", fmt.Errorf("upload source: %w", err)
	}
	return upload.GetTarballObjectRef(), nil
}

// put sends data to the presigned URL. The URL is a credential, so no error carries it.
func put(ctx context.Context, target string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(data))
	if err != nil {
		return errors.New("the server returned an invalid upload URL")
	}
	client := &http.Client{
		Timeout:       uploadTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return fmt.Errorf("could not reach the object store: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("the object store answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}
