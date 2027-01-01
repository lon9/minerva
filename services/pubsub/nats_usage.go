package pubsub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	// accountStatzSubject asks every server of the cluster for per-Account
	// statistics; only a system account user may use it.
	accountStatzSubject = "$SYS.REQ.ACCOUNT.PING.STATZ"

	// statzFirstReplyWait bounds the wait for the first server's answer, and
	// statzIdleGap the quiet time after which the remaining servers are assumed
	// to have answered. Connections are counted per server, so every reply is summed.
	statzFirstReplyWait = 2 * time.Second
	statzIdleGap        = 250 * time.Millisecond
)

var _ UsageSource = (*NATSBackend)(nil)

// Usage implements UsageSource: retained messages and bytes summed over the
// Account's Streams, and open connections summed over the cluster's servers.
func (b *NATSBackend) Usage(ctx context.Context, acct AccountRef) (Usage, error) {
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return Usage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var out Usage
	streams := js.ListStreams(ctx)
	for info := range streams.Info() {
		out.RetainedMessages += int64(info.State.Msgs)
		out.RetainedBytes += int64(info.State.Bytes)
	}
	if err := streams.Err(); err != nil {
		return Usage{}, fmt.Errorf("pubsub: list streams of %s: %w", acct.PublicKey, err)
	}
	out.Connections, err = b.accountConnections(ctx, acct.PublicKey)
	if err != nil {
		return Usage{}, err
	}
	out.SampleTime = time.Now()
	return out, nil
}

// accountConnections sums the Account's client connections over every server
// that answers the STATZ ping.
func (b *NATSBackend) accountConnections(ctx context.Context, accountPublicKey string) (int32, error) {
	payload, err := json.Marshal(map[string]any{"accounts": []string{accountPublicKey}, "include_unused": true})
	if err != nil {
		return 0, fmt.Errorf("pubsub: encode statz request: %w", err)
	}
	var total int32
	err = b.pingServers(ctx, accountStatzSubject, payload, func(data []byte) error {
		conns, err := connectionsIn(data, accountPublicKey)
		total += conns
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("pubsub: account statz of %s: %w", accountPublicKey, err)
	}
	return total, nil
}

// pingServers sends a system-account request that every server of the cluster
// answers and passes each reply to handle. It returns once the first reply has
// arrived and the servers have then been quiet for statzIdleGap; no reply at
// all is an error.
func (b *NATSBackend) pingServers(ctx context.Context, subject string, payload []byte, handle func([]byte) error) error {
	conn, err := b.systemConn(ctx)
	if err != nil {
		return err
	}
	inbox := conn.NewInbox()
	sub, err := conn.SubscribeSync(inbox)
	if err != nil {
		return fmt.Errorf("pubsub: subscribe for replies to %s: %w", subject, err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	if err := conn.PublishRequest(subject, inbox, payload); err != nil {
		return fmt.Errorf("pubsub: request %s: %w", subject, err)
	}

	wait := statzFirstReplyWait
	for replies := 0; ; replies++ {
		waitCtx, cancel := context.WithTimeout(ctx, wait)
		msg, err := sub.NextMsgWithContext(waitCtx)
		cancel()
		if err != nil {
			if replies > 0 && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout)) {
				return nil
			}
			return err
		}
		if err := handle(msg.Data); err != nil {
			return err
		}
		wait = statzIdleGap
	}
}

// connectionsIn reads one server's STATZ reply.
func connectionsIn(data []byte, accountPublicKey string) (int32, error) {
	var resp struct {
		Data struct {
			Accounts []struct {
				Account string `json:"acc"`
				Conns   int32  `json:"conns"`
			} `json:"account_statz"`
		} `json:"data"`
		Error *struct {
			Code        int    `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, fmt.Errorf("pubsub: unreadable statz reply: %w", err)
	}
	if resp.Error != nil {
		return 0, fmt.Errorf("pubsub: statz of %s: %d %s", accountPublicKey, resp.Error.Code, resp.Error.Description)
	}
	for _, a := range resp.Data.Accounts {
		if a.Account == accountPublicKey {
			return a.Conns, nil
		}
	}
	return 0, nil
}

// jszSubject asks every server for its JetStream state; only a system account
// user may use it.
const jszSubject = "$SYS.REQ.SERVER.PING.JSZ"

// ServerStorage is one NATS server's JetStream file-storage budget and what is
// set aside of it. A Stream is placed only on a server whose budget still has
// room for its MaxBytes, counting every Stream's MaxBytes (used or not).
// Accounts carry no disk limit, so nothing else is reserved.
type ServerStorage struct {
	Server        string
	MaxBytes      uint64
	ReservedBytes uint64
}

// CapacitySource reports the storage budget of every Tenant NATS server.
type CapacitySource interface {
	StorageCapacity(ctx context.Context) ([]ServerStorage, error)
}

var _ CapacitySource = (*NATSBackend)(nil)

// jszReply is one server's answer to jszSubject.
type jszReply struct {
	Server struct {
		Name string `json:"name"`
	} `json:"server"`
	Data struct {
		ReservedStorage uint64 `json:"reserved_storage"`
		Config          struct {
			MaxStorage int64 `json:"max_storage"`
		} `json:"config"`
	} `json:"data"`
	Error *struct {
		Code        int    `json:"code"`
		Description string `json:"description"`
	} `json:"error"`
}

func (b *NATSBackend) pingJSZ(ctx context.Context, request string, handle func(jszReply)) error {
	return b.pingServers(ctx, jszSubject, []byte(request), func(data []byte) error {
		var resp jszReply
		if err := json.Unmarshal(data, &resp); err != nil {
			return fmt.Errorf("pubsub: unreadable jsz reply: %w", err)
		}
		if resp.Error != nil {
			return fmt.Errorf("pubsub: jsz: %d %s", resp.Error.Code, resp.Error.Description)
		}
		handle(resp)
		return nil
	})
}

// StorageCapacity implements CapacitySource.
func (b *NATSBackend) StorageCapacity(ctx context.Context) ([]ServerStorage, error) {
	var out []ServerStorage
	err := b.pingJSZ(ctx, "{}", func(resp jszReply) {
		max := uint64(0)
		if resp.Data.Config.MaxStorage > 0 {
			max = uint64(resp.Data.Config.MaxStorage)
		}
		out = append(out, ServerStorage{Server: resp.Server.Name, MaxBytes: max, ReservedBytes: resp.Data.ReservedStorage})
	})
	if err != nil {
		return nil, fmt.Errorf("pubsub: jetstream storage capacity: %w", err)
	}
	return out, nil
}
