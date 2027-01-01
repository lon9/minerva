package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/clusterprobe"
)

// check really dials: one listening address, expected open and closed.
func TestCheckWritesAResultForEveryProbe(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	probes, err := clusterprobe.EncodeProbes([]clusterprobe.Probe{
		{Name: "open", Type: clusterprobe.TypeTCP, Address: listener.Addr().String(), Expect: clusterprobe.ExpectOpen},
		{Name: "leak", Type: clusterprobe.TypeTCP, Address: listener.Addr().String(), Expect: clusterprobe.ExpectClosed},
	})
	require.NoError(t, err)
	message := filepath.Join(t.TempDir(), "message")
	var out bytes.Buffer

	err = run(context.Background(), []string{"check", "--result-file", message}, func(string) string { return probes }, &out)

	require.NoError(t, err, "a failed probe is a result, not a failure to check")
	raw, err := os.ReadFile(message)
	require.NoError(t, err)
	results, err := clusterprobe.DecodeResults(string(raw))
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.True(t, results[0].Pass)
	assert.False(t, results[1].Pass)
	assert.Contains(t, out.String(), "leak")
}

func TestCheckWritesAndReadsBackAFile(t *testing.T) {
	directory := t.TempDir()
	missing := filepath.Join(directory, "missing")
	probes, err := clusterprobe.EncodeProbes([]clusterprobe.Probe{
		{Name: "volume", Type: clusterprobe.TypeWrite, Address: directory, Expect: clusterprobe.ExpectOpen},
		{Name: "no-directory", Type: clusterprobe.TypeWrite, Address: missing, Expect: clusterprobe.ExpectOpen},
	})
	require.NoError(t, err)
	message := filepath.Join(t.TempDir(), "message")
	before := probeAttempts
	probeAttempts = 1
	t.Cleanup(func() { probeAttempts = before })

	err = run(context.Background(), []string{"check", "--result-file", message}, func(string) string { return probes }, &bytes.Buffer{})

	require.NoError(t, err)
	raw, err := os.ReadFile(message)
	require.NoError(t, err)
	results, err := clusterprobe.DecodeResults(string(raw))
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.True(t, results[0].Pass, results[0].Got)
	assert.False(t, results[1].Pass)
	// The probe leaves nothing on the volume.
	left, err := os.ReadDir(directory)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestRunRefusesWhatItCannotDo(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"check"}} {
		err := run(context.Background(), args, func(string) string { return "" }, &bytes.Buffer{})

		assert.Error(t, err, "%v", args)
	}
}

func TestServeStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := run(ctx, []string{"serve", "--listen", "127.0.0.1:0"}, func(string) string { return "" }, &bytes.Buffer{})

	assert.NoError(t, err)
}

// freeAddress is a loopback address nothing listens on at the time.
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())
	return listener.Addr().String()
}

func TestServeAcceptsConnectionsUntilItsContextEnds(t *testing.T) {
	address := freeAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)

	go func() {
		done <- run(ctx, []string{"serve", "--listen", address}, func(string) string { return "" }, &bytes.Buffer{})
	}()

	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", address)
		return err == nil && conn.Close() == nil
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestServeReportsAnAddressItCannotListenOn(t *testing.T) {
	err := run(context.Background(), []string{"serve", "--listen", "not an address"},
		func(string) string { return "" }, &bytes.Buffer{})

	assert.ErrorContains(t, err, "listen on")
}

// Without its results the check did not happen, so the Pod must not succeed.
func TestCheckFailsWhenItCannotReport(t *testing.T) {
	probes, err := clusterprobe.EncodeProbes([]clusterprobe.Probe{
		{Name: "closed", Type: clusterprobe.TypeTCP, Address: freeAddress(t), Expect: clusterprobe.ExpectClosed},
	})
	require.NoError(t, err)

	err = run(context.Background(), []string{"check", "--result-file", t.TempDir()},
		func(string) string { return probes }, &bytes.Buffer{})

	assert.ErrorContains(t, err, "write the results")
}
