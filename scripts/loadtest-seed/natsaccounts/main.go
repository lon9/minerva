// Command loadtest-seed/natsaccounts measures how a Tenant NATS server (the
// nats-tenant chart's operator-mode, full-resolver, JetStream setup) scales
// with the number of Accounts, to answer "how many Projects fit in one
// cluster" (docs/architecture/scalability-design.md 4.3, docs/todo/scalability-implementation-todo.md 5.1 #6). It is a harness, not a
// service: Accounts are plain Account JWTs pushed through the system account,
// each with a few JetStream Streams, mirroring what pubsub-admin creates for a
// Project's first Topic (ADR-0106).
//
// Two steps, sharing a state directory (-dir):
//
//	go run ./scripts/loadtest-seed/natsaccounts -dir D -init
//	  writes D/nats.conf, D/operator.jwt and D/state.json (operator seeds and a
//	  system user .creds). Mount D at /etc/nats-tenant in a nats server.
//	go run ./scripts/loadtest-seed/natsaccounts -dir D -server nats://127.0.0.1:PORT -from 0 -to 500 -streams 2
//	  creates Accounts [from, to) and -streams Streams in each, reporting the
//	  time taken. Run it repeatedly with growing ranges and sample the server
//	  between runs.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"github.com/lon9/minerva/pkg/natsaccount"
)

type memStore struct {
	mu    sync.Mutex
	seeds map[string][]byte
}

func (m *memStore) Get(_ context.Context, ref string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.seeds[ref]; ok {
		return s, nil
	}
	return nil, natsaccount.ErrKeyNotFound
}

func (m *memStore) Put(_ context.Context, ref string, seed []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seeds[ref] = seed
	return nil
}

func (m *memStore) Delete(_ context.Context, ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.seeds, ref)
	return nil
}

type state struct {
	Identity string `json:"identity"` // operator identity seed
	Signing  string `json:"signing"`  // operator signing seed
	SysCreds string `json:"sysCreds"`
}

const (
	identityRef = "identity"
	signingRef  = "signing"
)

func main() {
	dir := flag.String("dir", "tmp/natsaccounts", "state directory")
	doInit := flag.Bool("init", false, "write the server conf and state, then exit")
	server := flag.String("server", "nats://127.0.0.1:4222", "NATS client URL")
	from := flag.Int("from", 0, "first Account index")
	to := flag.Int("to", 100, "one past the last Account index")
	streams := flag.Int("streams", 2, "Streams per Account")
	workers := flag.Int("workers", 8, "concurrent Accounts")
	replicas := flag.Int("replicas", 1, "Stream replicas (3 against a 3-node cluster)")
	streamMiB := flag.Int64("stream-mib", 0, "per-Stream MaxBytes in MiB (0: a quarter of -disk-mib). JetStream in cluster mode reserves the sum of Stream MaxBytes against each server's max_store")
	diskMiB := flag.Int64("disk-mib", 64, "per-Project storage (MiB) the default -stream-mib is a quarter of")
	flag.Parse()
	var err error
	if *doInit {
		err = initState(*dir)
	} else {
		err = populate(*dir, *server, *from, *to, *streams, *workers, *diskMiB, *replicas, *streamMiB)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "natsaccounts:", err)
		os.Exit(1)
	}
}

func initState(dir string) error {
	ctx := context.Background()
	store := &memStore{seeds: map[string][]byte{}}
	if _, err := natsaccount.EnsureOperatorKey(ctx, store, identityRef); err != nil {
		return err
	}
	if _, err := natsaccount.EnsureOperatorKey(ctx, store, signingRef); err != nil {
		return err
	}
	idSigner, err := natsaccount.NewKeySigner(ctx, store, identityRef)
	if err != nil {
		return err
	}
	sgSigner, err := natsaccount.NewKeySigner(ctx, store, signingRef)
	if err != nil {
		return err
	}
	opKP, err := nkeys.FromSeed(bytes.TrimSpace(store.seeds[identityRef]))
	if err != nil {
		return err
	}
	sys, _ := nkeys.CreateAccount()
	sysPub, _ := sys.PublicKey()
	oc := jwt.NewOperatorClaims(idSigner.OperatorPublicKey())
	oc.SigningKeys.Add(sgSigner.OperatorPublicKey())
	oc.SystemAccount = sysPub
	opJWT, err := oc.Encode(opKP)
	if err != nil {
		return err
	}
	sysJWT, err := idSigner.SignAccount(ctx, jwt.NewAccountClaims(sysPub))
	if err != nil {
		return err
	}
	user, _ := nkeys.CreateUser()
	userPub, _ := user.PublicKey()
	userSeed, _ := user.Seed()
	userJWT, err := jwt.NewUserClaims(userPub).Encode(sys)
	if err != nil {
		return err
	}
	creds, err := jwt.FormatUserConfig(userJWT, userSeed)
	if err != nil {
		return err
	}
	conf := fmt.Sprintf(`port: 4222
http: 8222
operator: /etc/nats-tenant/operator.jwt
system_account: %[1]s
resolver {
  type: full
  dir: /data/jwt
  allow_delete: true
  interval: "2m"
}
resolver_preload {
  %[1]s: %[2]s
}
jetstream {
  store_dir: /data/js
}
`, sysPub, sysJWT)
	st, _ := json.Marshal(state{Identity: string(store.seeds[identityRef]), Signing: string(store.seeds[signingRef]), SysCreds: string(creds)})
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, data := range map[string][]byte{"nats.conf": []byte(conf), "operator.jwt": []byte(opJWT), "state.json": st} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	fmt.Println("wrote", dir)
	return nil
}

func populate(dir, server string, from, to, streams, workers int, diskMiB int64, replicas int, streamMiB int64) error {
	ctx := context.Background()
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return err
	}
	var st state
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	store := &memStore{seeds: map[string][]byte{identityRef: []byte(st.Identity), signingRef: []byte(st.Signing)}}
	signer, err := natsaccount.NewKeySigner(ctx, store, signingRef)
	if err != nil {
		return err
	}
	credsPath := filepath.Join(dir, "sys.creds")
	if err := os.WriteFile(credsPath, []byte(st.SysCreds), 0o600); err != nil {
		return err
	}
	sysConn, err := nats.Connect(server, nats.UserCredentials(credsPath))
	if err != nil {
		return fmt.Errorf("connect as system user: %w", err)
	}
	defer sysConn.Close()

	start := time.Now()
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		failed  int
		firstEr error
		sem     = make(chan struct{}, workers)
	)
	for i := from; i < to; i++ {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := oneAccount(ctx, signer, sysConn, server, i, streams, diskMiB, replicas, streamMiB); err != nil {
				mu.Lock()
				failed++
				if firstEr == nil {
					firstEr = err
				}
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	fmt.Printf("accounts [%d,%d) streams/account=%d elapsed=%s failed=%d\n", from, to, streams, time.Since(start).Round(time.Millisecond), failed)
	if firstEr != nil {
		fmt.Println("first error:", firstEr)
	}
	return nil
}

func oneAccount(ctx context.Context, signer *natsaccount.KeySigner, sysConn *nats.Conn, server string, i, streams int, diskMiB int64, replicas int, streamMiB int64) error {
	keys, err := signer.NewAccountKeys(ctx)
	if err != nil {
		return err
	}
	token, err := natsaccount.EncodeAccountJWT(ctx, signer, natsaccount.AccountSpec{
		Name: fmt.Sprintf("loadtest-%d", i), PublicKey: keys.AccountPublicKey, SigningKeys: []string{keys.SigningPublicKey},
		Limits: natsaccount.AccountLimits{MaxConnections: 100, MaxPayloadBytes: 1 << 20, MaxStreams: 100, MaxConsumers: 100},
	}, time.Now())
	if err != nil {
		return err
	}
	msg, err := sysConn.Request("$SYS.REQ.CLAIMS.UPDATE", []byte(token), 10*time.Second)
	if err != nil {
		return fmt.Errorf("push account jwt: %w", err)
	}
	if bytes.Contains(msg.Data, []byte("error")) {
		return fmt.Errorf("push account jwt: %s", msg.Data)
	}
	// A user with full access inside its own Account: the harness is not
	// testing permissions.
	ukp, _ := nkeys.CreateUser()
	upub, _ := ukp.PublicKey()
	uc := jwt.NewUserClaims(upub)
	uc.IssuerAccount = keys.AccountPublicKey
	ujwt, err := signer.SignUser(ctx, keys.SigningKeyRef, uc)
	if err != nil {
		return err
	}
	conn, err := nats.Connect(server, nats.UserJWT(func() (string, error) { return ujwt, nil }, ukp.Sign))
	if err != nil {
		return fmt.Errorf("connect as account user: %w", err)
	}
	defer conn.Close()
	js, err := conn.JetStream()
	if err != nil {
		return err
	}
	streamBytes := (diskMiB / 4) << 20
	if streamMiB > 0 {
		streamBytes = streamMiB << 20
	}
	for s := 0; s < streams; s++ {
		if _, err := js.AddStream(&nats.StreamConfig{
			Name: fmt.Sprintf("T%d", s), Subjects: []string{fmt.Sprintf("t%d.>", s)},
			Storage: nats.FileStorage, MaxBytes: streamBytes, Replicas: replicas,
		}); err != nil {
			return fmt.Errorf("add stream: %w", err)
		}
		if _, err := js.AddConsumer(fmt.Sprintf("T%d", s), &nats.ConsumerConfig{Durable: "c", AckPolicy: nats.AckExplicitPolicy}); err != nil {
			return fmt.Errorf("add consumer: %w", err)
		}
	}
	return nil
}
