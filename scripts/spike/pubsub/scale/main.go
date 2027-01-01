// PubSub スパイク16(c): Account数を増やしたときの Account JWT サイズ・push時間・メモリ・再起動時間を測る。
// operator mode + nats-resolver(full) の nats-server を子プロセスで起動し、system account 経由で
// Account JWT を push する。使い方: go run ./scripts/spike/pubsub/scale -server /path/to/nats-server -n 1000,5000
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func pub(kp nkeys.KeyPair) string { return must(kp.PublicKey()) }

type env struct {
	opKP, sysKP, sysUserKP nkeys.KeyPair
	opJWT, sysJWT          string
	sysCreds               nats.Option
}

func newEnv() *env {
	e := &env{}
	e.opKP = must(nkeys.CreateOperator())
	e.sysKP = must(nkeys.CreateAccount())
	e.sysUserKP = must(nkeys.CreateUser())
	oc := jwt.NewOperatorClaims(pub(e.opKP))
	oc.SystemAccount = pub(e.sysKP)
	e.opJWT = must(oc.Encode(e.opKP))
	e.sysJWT = must(jwt.NewAccountClaims(pub(e.sysKP)).Encode(e.opKP))
	uc := jwt.NewUserClaims(pub(e.sysUserKP))
	uc.IssuerAccount = ""
	ujwt := must(uc.Encode(e.sysKP))
	seed := must(e.sysUserKP.Seed())
	e.sysCreds = nats.UserJWTAndSeed(ujwt, string(seed))
	return e
}

func (e *env) conf(dir string, port int) string {
	opPath := filepath.Join(dir, "operator.jwt")
	_ = os.WriteFile(opPath, []byte(e.opJWT), 0o600)
	conf := fmt.Sprintf(`listen: 127.0.0.1:%d
operator: %s
system_account: %s
resolver {
  type: full
  dir: %q
  allow_delete: true
  interval: "2m"
  limit: 1000000
}
resolver_preload { %s: %s }
jetstream { store_dir: %q }
`, port, opPath, pub(e.sysKP), filepath.Join(dir, "jwt"), pub(e.sysKP), e.sysJWT, filepath.Join(dir, "js"))
	p := filepath.Join(dir, "nats.conf")
	_ = os.MkdirAll(filepath.Join(dir, "jwt"), 0o700)
	_ = os.WriteFile(p, []byte(conf), 0o600)
	return p
}

func rssMB(pid int) float64 {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return -1
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") {
			f := strings.Fields(l)
			kb, _ := strconv.Atoi(f[1])
			return float64(kb) / 1024
		}
	}
	return -1
}

func start(bin, conf string, port int) (*exec.Cmd, time.Duration) {
	t0 := time.Now()
	cmd := exec.Command(bin, "-c", conf)
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	for {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cmd, time.Since(t0)
}

type acct struct {
	kp, signKP nkeys.KeyPair
	jwt        string
}

func newAccount(e *env, revocations int) acct {
	kp := must(nkeys.CreateAccount())
	sk := must(nkeys.CreateAccount())
	c := jwt.NewAccountClaims(pub(kp))
	c.SigningKeys.Add(pub(sk))
	c.Limits.Conn = 100
	c.Limits.Payload = 1 << 20
	c.Limits.JetStreamLimits = jwt.JetStreamLimits{DiskStorage: 64 << 20, MemoryStorage: -1, Streams: 10, Consumer: 50}
	// 設計の公開用export（MAX_DELIVERIESのadvisory）相当を1件入れる
	c.Exports.Add(&jwt.Export{Name: "dlq", Subject: "$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.>", Type: jwt.Stream})
	for range revocations {
		c.Revoke(pub(must(nkeys.CreateUser())))
	}
	return acct{kp: kp, signKP: sk, jwt: must(c.Encode(e.opKP))}
}

func pushAll(nc *nats.Conn, accts []acct) time.Duration {
	t0 := time.Now()
	var wg sync.WaitGroup
	sem := make(chan struct{}, 64)
	var mu sync.Mutex
	fails := 0
	for _, a := range accts {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			_, err := nc.Request("$SYS.REQ.CLAIMS.UPDATE", []byte(a.jwt), 10*time.Second)
			if err != nil {
				mu.Lock()
				fails++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if fails > 0 {
		fmt.Printf("  push failures: %d\n", fails)
	}
	return time.Since(t0)
}

func userConn(url string, a acct) (*nats.Conn, error) {
	ukp := must(nkeys.CreateUser())
	uc := jwt.NewUserClaims(pub(ukp))
	uc.IssuerAccount = pub(a.kp)
	uc.Expires = time.Now().Add(time.Hour).Unix()
	uj := must(uc.Encode(a.signKP))
	return nats.Connect(url, nats.UserJWTAndSeed(uj, string(must(ukp.Seed()))), nats.Timeout(10*time.Second))
}

func dirSizeMB(dir string) float64 {
	var s int64
	_ = filepath.Walk(dir, func(_ string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			s += i.Size()
		}
		return nil
	})
	return float64(s) / 1024 / 1024
}

func main() {
	bin := flag.String("server", "nats-server", "nats-server binary")
	ns := flag.String("n", "1000,5000", "account counts (cumulative)")
	jsN := flag.Int("js", 500, "accounts to touch JetStream on")
	flag.Parse()

	e := newEnv()
	fmt.Println("== Account JWT size by revocations (bytes)")
	for _, r := range []int{0, 100, 1000, 5000} {
		a := newAccount(e, r)
		fmt.Printf("  revocations=%-5d jwt=%d\n", r, len(a.jwt))
	}

	dir := must(os.MkdirTemp("", "spike16-scale"))
	defer os.RemoveAll(dir)
	port := 14222
	conf := e.conf(dir, port)
	cmd, up := start(*bin, conf, port)
	fmt.Printf("== server up (empty) in %v rss=%.0fMB\n", up.Round(time.Millisecond), rssMB(cmd.Process.Pid))
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	sys := must(nats.Connect(url, e.sysCreds))

	var all []acct
	for _, s := range strings.Split(*ns, ",") {
		target := must(strconv.Atoi(s))
		batch := make([]acct, 0, target-len(all))
		for len(all)+len(batch) < target {
			batch = append(batch, newAccount(e, 0))
		}
		d := pushAll(sys, batch)
		all = append(all, batch...)
		fmt.Printf("== accounts=%d: pushed %d in %v (%.0f/s) jwtdir=%.1fMB rss=%.0fMB\n",
			len(all), len(batch), d.Round(time.Millisecond), float64(len(batch))/d.Seconds(),
			dirSizeMB(filepath.Join(dir, "jwt")), rssMB(cmd.Process.Pid))

		// ランダムなAccountに接続してStreamを作る（JetStream有効化のコストを含む初回接続）
		t0 := time.Now()
		for _, i := range rand.Perm(len(all))[:min(*jsN, len(all))] {
			nc, err := userConn(url, all[i])
			if err != nil {
				fmt.Println("  connect error:", err)
				continue
			}
			js, _ := nc.JetStream()
			if _, err := js.AddStream(&nats.StreamConfig{Name: "T", Subjects: []string{"t.T"}, Storage: nats.FileStorage, MaxBytes: 1 << 20}); err != nil {
				fmt.Println("  addstream error:", err)
			}
			nc.Close()
		}
		fmt.Printf("   connect+AddStream x%d: %v (%.1fms each) rss=%.0fMB js_dir=%.1fMB\n", min(*jsN, len(all)),
			time.Since(t0).Round(time.Millisecond), float64(time.Since(t0).Milliseconds())/float64(min(*jsN, len(all))),
			rssMB(cmd.Process.Pid), dirSizeMB(filepath.Join(dir, "js")))
	}
	sys.Close()
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	time.Sleep(500 * time.Millisecond)
	cmd2, up2 := start(*bin, conf, port)
	fmt.Printf("== restart with %d accounts (%d with JS streams): ready in %v rss=%.0fMB\n", len(all), min(*jsN, len(all)), up2.Round(time.Millisecond), rssMB(cmd2.Process.Pid))
	time.Sleep(3 * time.Second)
	fmt.Printf("   +3s rss=%.0fMB\n", rssMB(cmd2.Process.Pid))
	_ = cmd2.Process.Kill()
	_, _ = cmd2.Process.Wait()
}
