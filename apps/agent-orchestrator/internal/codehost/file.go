package codehost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
)

// File implements Host.
func (g *GitHub) File(ctx context.Context, path string, maxBytes int) ([]byte, error) {
	body, err := g.call(ctx, http.MethodGet, "/contents/"+(&url.URL{Path: path}).EscapedPath(), nil, http.StatusOK)
	if refusal := (*refusal)(nil); errors.As(err, &refusal) && refusal.status == http.StatusNotFound {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Size     int    `json:"size"`
		Content  string `json:"content"`
	}
	// A directory is a list.
	if err := json.Unmarshal(body, &file); err != nil || file.Type != "file" {
		return nil, fmt.Errorf("read %s: it is not a file", path)
	}
	if file.Size > maxBytes {
		return nil, fmt.Errorf("read %s: it is larger than %d bytes", path, maxBytes)
	}
	content, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
	if err != nil || file.Encoding != "base64" || len(content) != file.Size {
		return nil, fmt.Errorf("read %s: GitHub's answer cannot be read", path)
	}
	return content, nil
}
