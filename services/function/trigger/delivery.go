// Package trigger is the body of function-trigger-dispatcher
// (ADR-0110): it pulls the messages of a PubSub Subscription and delivers each
// one to a Function as a binary-mode CloudEvents HTTP request. A 2xx answer
// acks the message; anything else naks it so the Consumer redelivers it within
// its max_deliver and ack_wait. Delivery is at least once.
package trigger

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// EventType is the CloudEvents type of every delivered message.
const EventType = "dev.minerva.pubsub.message.v1"

// maxErrorBodyBytes bounds how much of a failing response ends up in the log.
const maxErrorBodyBytes = 512

const defaultContentType = "application/octet-stream"

// Delivery sends one message to one Function endpoint.
type Delivery struct {
	// Client must not follow redirects (see NewClient): a 3xx is a failed
	// delivery, and following it would send the message somewhere the trigger
	// never named.
	Client *http.Client
	// URL is the Function's in-cluster address including the trigger's path.
	URL string
	// Source is the CloudEvents source, identifying the Topic.
	Source string
	// Timeout bounds one HTTP call.
	Timeout time.Duration
}

// dialTimeout bounds opening the connection NewClientVia makes; the call itself
// is bounded by Delivery.Timeout.
const dialTimeout = 10 * time.Second

// NewClient returns an HTTP client that never follows redirects.
func NewClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// NewClientVia is NewClient, but every connection goes to addr (host:port)
// whatever the request URL says. The URL and its Host header are unchanged, so
// the receiving Traefik routes the request by the Function's in-cluster name.
// It is for running the dispatcher outside the cluster, where that name does not
// resolve (FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR).
func NewClientVia(addr string) *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout}
	client := NewClient()
	client.Transport = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
	}
	return client
}

// Deliver POSTs msg and returns nil only on a 2xx response.
func (d Delivery) Deliver(ctx context.Context, msg jetstream.Msg) error {
	meta, err := msg.Metadata()
	if err != nil {
		return fmt.Errorf("trigger: message metadata: %w", err)
	}
	if d.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.Timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(msg.Data()))
	if err != nil {
		return fmt.Errorf("trigger: build request: %w", err)
	}
	contentType := msg.Headers().Get("Content-Type")
	if contentType == "" {
		contentType = defaultContentType
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("ce-specversion", "1.0")
	req.Header.Set("ce-id", meta.Stream+"/"+strconv.FormatUint(meta.Sequence.Stream, 10))
	req.Header.Set("ce-source", d.Source)
	req.Header.Set("ce-type", EventType)
	req.Header.Set("ce-time", meta.Timestamp.UTC().Format(time.RFC3339Nano))
	resp, err := d.Client.Do(req)
	if err != nil {
		return fmt.Errorf("trigger: deliver: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	return fmt.Errorf("trigger: function answered %d: %s", resp.StatusCode, snippet)
}
