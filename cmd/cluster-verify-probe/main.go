// Command cluster-verify-probe is the program of the test Pods that
// `minerva-operator clusters verify` runs in a joined cluster (design 6.4).
//
//	cluster-verify-probe serve [--listen :8080]   accept connections, for other Pods to try
//	cluster-verify-probe check                    try the probes in VERIFY_PROBES
//
// check also writes to a mounted volume when a probe asks for it.
//
// check reports through the container's termination message, so reading its
// results needs no access to Pod logs. It exits with an error only when it could
// not check: a probe that fails is a result.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lon9/minerva/pkg/clusterprobe"
)

const (
	defaultListen     = ":8080"
	defaultResultFile = "/dev/termination-log"
	// An open probe is tried for about half a minute, which covers what lags
	// behind a new Pod: its policies and the cluster's DNS.
	probeInterval = 3 * time.Second
	probeTimeout  = 3 * time.Second
)

// probeAttempts is a variable so that a test of a failing probe need not wait.
var probeAttempts = 6

const usage = "usage: cluster-verify-probe serve [--listen address] | check [--result-file path]"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "cluster-verify-probe:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch args[0] {
	case "serve":
		listen := flags.String("listen", defaultListen, "address to accept connections on")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		return serve(ctx, *listen)
	case "check":
		resultFile := flags.String("result-file", defaultResultFile, "file to write the results to")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		return check(ctx, getenv, *resultFile, out)
	}
	return errors.New(usage)
}

// serve accepts connections and closes them, until ctx ends.
func serve(ctx context.Context, address string) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("listen on %s: %w", address, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept: %w", err)
		}
		_ = conn.Close()
	}
}

func check(ctx context.Context, getenv func(string) string, resultFile string, out io.Writer) error {
	probes, err := clusterprobe.DecodeProbes(getenv(clusterprobe.EnvProbes))
	if err != nil {
		return fmt.Errorf("%s: %w", clusterprobe.EnvProbes, err)
	}
	dialer := &net.Dialer{}
	runner := clusterprobe.Runner{
		Dial: func(ctx context.Context, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", address)
		},
		Lookup: func(ctx context.Context, name string) error {
			_, err := net.DefaultResolver.LookupHost(ctx, name)
			return err
		},
		Handshake: handshake(getenv(clusterprobe.EnvPlatformCA)),
		Write:     writeAndReadBack,
		Attempts:  probeAttempts, Interval: probeInterval, Timeout: probeTimeout,
	}
	results := runner.Run(ctx, probes)
	for _, r := range results {
		if _, err := fmt.Fprintf(out, "%s pass=%t %s\n", r.Name, r.Pass, r.Got); err != nil {
			return fmt.Errorf("print the results: %w", err)
		}
	}
	message, err := clusterprobe.EncodeResults(results)
	if err != nil {
		return err
	}
	if err := os.WriteFile(resultFile, message, 0o600); err != nil {
		return fmt.Errorf("write the results: %w", err)
	}
	return nil
}

// writeAndReadBack writes a file in directory, flushes it to the volume, reads
// it back and removes it.
func writeAndReadBack(_ context.Context, directory string) (err error) {
	const content = "cluster-verify-probe"
	file, err := os.CreateTemp(directory, "verify-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(file.Name())) }()
	_, err = file.WriteString(content)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	got, err := os.ReadFile(file.Name())
	if err != nil {
		return err
	}
	if string(got) != content {
		return fmt.Errorf("read back %q, want %q", got, content)
	}
	return nil
}

// handshake verifies a server's certificate for the host it is addressed by,
// with the publicly trusted roots or with platformCA alone.
func handshake(platformCA string) func(context.Context, string, clusterprobe.Roots) error {
	return func(ctx context.Context, address string, roots clusterprobe.Roots) error {
		// A nil RootCAs means the roots of the image.
		config := &tls.Config{MinVersion: tls.VersionTLS12}
		if roots == clusterprobe.RootsPlatform {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM([]byte(platformCA)) {
				return fmt.Errorf("%s holds no certificate", clusterprobe.EnvPlatformCA)
			}
			config.RootCAs = pool
		}
		conn, err := (&tls.Dialer{Config: config}).DialContext(ctx, "tcp", address)
		if err != nil {
			return err
		}
		return conn.Close()
	}
}
