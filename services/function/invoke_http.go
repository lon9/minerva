package function

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// HTTPInvoker sends the request over HTTPS to one fixed address (Traefik's
// "apps" entrypoint) while presenting the Function's hostname as URL host, Host
// header and SNI, so Traefik routes it like any outside caller (ADR-0113).
type HTTPInvoker struct {
	client *http.Client
}

var _ Invoker = (*HTTPInvoker)(nil)

// NewHTTPInvoker dials addr (host:port) for every request. tlsConfig verifies
// the endpoint's certificate; nil uses the system roots.
func NewHTTPInvoker(addr string, tlsConfig *tls.Config) *HTTPInvoker {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig:     tlsConfig,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	return &HTTPInvoker{client: &http.Client{
		Transport: transport,
		// A redirect is an answer to show, not a hop to follow: following it
		// would let the Function pick the next destination.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (i *HTTPInvoker) Invoke(ctx context.Context, in InvokeInput) (InvokeResult, error) {
	target, err := url.Parse("https://" + in.Hostname + in.Path)
	if err != nil || target.Host != in.Hostname || target.User != nil {
		return InvokeResult{}, invalidArgument("path does not resolve to the function's endpoint")
	}
	ctx, cancel := context.WithTimeout(ctx, in.Timeout)
	defer cancel()

	var body io.Reader
	if len(in.Body) > 0 {
		body = bytes.NewReader(in.Body)
	}
	req, err := http.NewRequestWithContext(ctx, in.Method, target.String(), body)
	if err != nil {
		return InvokeResult{}, invalidArgument("invalid request")
	}
	for name, value := range in.Headers {
		req.Header.Set(name, value)
	}
	if in.Authorization != "" {
		req.Header.Set("Authorization", in.Authorization)
	}

	start := time.Now()
	resp, err := i.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return InvokeResult{}, ErrInvokeTimeout
		}
		if ctx.Err() != nil {
			return InvokeResult{}, ctx.Err()
		}
		return InvokeResult{}, errors.Join(ErrInvokeFailed, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxInvokeResponseBodyBytes+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return InvokeResult{}, ErrInvokeTimeout
		}
		return InvokeResult{}, errors.Join(ErrInvokeFailed, err)
	}
	truncated := len(data) > MaxInvokeResponseBodyBytes
	if truncated {
		data = data[:MaxInvokeResponseBodyBytes]
	}
	return InvokeResult{
		StatusCode: resp.StatusCode,
		Headers:    flattenResponseHeaders(resp.Header),
		Body:       data,
		Truncated:  truncated,
		Duration:   time.Since(start),
	}, nil
}

// flattenResponseHeaders joins repeated values with ", " and drops headers past
// the count and size caps.
func flattenResponseHeaders(h http.Header) map[string]string {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make(map[string]string, len(names))
	total := 0
	for _, name := range names {
		if len(out) >= maxInvokeResponseHeaders {
			break
		}
		value := strings.Join(h[name], ", ")
		if total += len(name) + len(value); total > maxInvokeResponseHeaderBytes {
			break
		}
		out[name] = value
	}
	return out
}
