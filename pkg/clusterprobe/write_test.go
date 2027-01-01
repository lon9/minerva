package clusterprobe

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRunner_WritesInTheDirectoryOfAWriteProbe(t *testing.T) {
	var written []string
	runner := (&network{}).runner()
	runner.Write = func(_ context.Context, directory string) error {
		written = append(written, directory)
		return nil
	}

	results := runner.Run(context.Background(), []Probe{{Name: "volume", Type: TypeWrite, Address: "/data", Expect: ExpectOpen}})

	assert.Equal(t, []Result{{Name: "volume", Pass: true, Got: "open"}}, results)
	assert.Equal(t, []string{"/data"}, written)
}

func TestRunner_ReportsWhyAWriteFailed(t *testing.T) {
	runner := (&network{}).runner()
	runner.Write = func(context.Context, string) error { return errors.New("read-only file system") }

	results := runner.Run(context.Background(), []Probe{{Name: "volume", Type: TypeWrite, Address: "/data", Expect: ExpectOpen}})

	assert.False(t, results[0].Pass)
	assert.Contains(t, results[0].Got, "read-only file system")
}

// A write that failed for any reason would pass for one that is refused.
func TestRunner_RefusesAWriteProbeItCannotJudge(t *testing.T) {
	results := (&network{}).runner().Run(context.Background(),
		[]Probe{{Name: "volume", Type: TypeWrite, Address: "/data", Expect: ExpectClosed}})

	assert.False(t, results[0].Pass)
	assert.Contains(t, results[0].Got, "only expect open")
}
