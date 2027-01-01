package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	maxResponseBytes  = 8 << 20
	maxErrorBodyBytes = 64 << 10
	maxSSELineBytes   = 1 << 20
)

// Config configures a provider adapter.
type Config struct {
	// BaseURL is the API root (for example https://api.openai.com/v1). The
	// Anthropic adapter defaults it to https://api.anthropic.com.
	BaseURL string
	APIKey  string
	// HTTPClient overrides the guarded default; tests and the development
	// exception inject one. Nil uses NewHTTPClient(HTTPOptions{}).
	HTTPClient *http.Client
}

func (c Config) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return NewHTTPClient(HTTPOptions{})
}

// postJSON sends body as JSON and returns the response only when it is 2xx.
// Redirects and error statuses become classified *Error values; the caller
// closes the returned body.
func postJSON(ctx context.Context, client *http.Client, url, apiKey string, headers map[string]string, body any) (*http.Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("llm: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, &Error{Kind: KindInvalidRequest, Message: "invalid endpoint URL"}
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, transportError(err, apiKey)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, &Error{Kind: KindInvalidRequest, Status: resp.StatusCode, Message: "endpoint responded with a redirect (redirects are not followed)"}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	return nil, newStatusError(resp.StatusCode, raw, apiKey)
}

func transportError(err error, apiKey string) error {
	if errors.Is(err, ErrBlockedAddress) {
		return &Error{Kind: KindInvalidRequest, Message: "endpoint address is not publicly routable", Err: ErrBlockedAddress}
	}
	return fmt.Errorf("llm: request failed: %s: %w", sanitizeMessage(err.Error(), apiKey), err)
}

// decodeJSON reads a bounded JSON response body into v.
func decodeJSON(body io.Reader, v any) error {
	if err := json.NewDecoder(io.LimitReader(body, maxResponseBytes)).Decode(v); err != nil {
		return &Error{Kind: KindUnavailable, Message: "malformed response from provider"}
	}
	return nil
}

// readSSE calls fn for each server-sent event with its name (possibly empty)
// and joined data. A stream that ends mid-event still dispatches the pending
// event.
func readSSE(r io.Reader, fn func(event, data string) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxSSELineBytes)
	var event string
	var data []string
	flush := func() error {
		if len(data) == 0 {
			event = ""
			return nil
		}
		err := fn(event, strings.Join(data, "\n"))
		event, data = "", nil
		return err
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := sc.Err(); err != nil {
		return &Error{Kind: KindUnavailable, Message: "stream read failed"}
	}
	return flush()
}

var errStreamDone = errors.New("stream done")

func streamTruncated() error {
	return &Error{Kind: KindUnavailable, Message: "stream ended before the model finished"}
}
