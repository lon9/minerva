package audit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/pkg/auditarchive"
)

// newVerifyArchiveCommand builds `minerva audit verify-archive`: an offline check
// of an archive bucket synced to a local directory, against the platform's keys
// from `minerva audit archive-keys --pem`. It never contacts the platform, so the
// answer does not depend on anything the platform serves at verification time.
func newVerifyArchiveCommand(_ *cmdutil.Factory) *cobra.Command {
	var dir, keysFile string
	cmd := &cobra.Command{
		Use:   "verify-archive",
		Short: "Verify a synced archive bucket's signed manifest chain offline",
		Long: `Verify a local copy of the archive bucket (for example from "aws s3 sync")
against the platform's signing keys saved with "minerva audit archive-keys --pem".

It checks every manifest's signature, that no manifest was removed or reordered,
that no time range was skipped, and that every data object matches its recorded
SHA-256. It cannot detect batches dropped from the end of the chain.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			keys, err := loadTrustedKeys(keysFile)
			if err != nil {
				return err
			}
			fsys := os.DirFS(dir)
			report, err := auditarchive.VerifyFS(fsys, keys)
			if err != nil {
				return fmt.Errorf("archive verification failed: %w", err)
			}
			if err := cmdutil.PrintResult(cmd, archiveReport(report), "OK: %d manifests, %d events verified\n", report.Manifests, report.Events); err != nil {
				return err
			}
			for _, o := range report.Orphans {
				fmt.Fprintf(cmdutil.Notes(cmd), "note: %s is not part of the chain (failed run or missing signature); it vouches for nothing\n", o)
			}
			warnUntrustedKeyCopies(cmd, fsys, keys)
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "directory holding the synced bucket (required)")
	cmd.Flags().StringVar(&keysFile, "keys", "", "PEM file of trusted public keys, from `minerva audit archive-keys --pem` (required)")
	cmd.MarkFlagRequired("dir")
	cmd.MarkFlagRequired("keys")
	return cmd
}

func loadTrustedKeys(path string) (auditarchive.KeySet, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read trusted keys: %w", err)
	}
	parsed, err := auditarchive.ParsePublicKeysPEM(data)
	if err != nil {
		return nil, fmt.Errorf("trusted keys %s: %w", path, err)
	}
	keys := make(auditarchive.KeySet, len(parsed))
	for _, k := range parsed {
		keys[k.KeyID] = k.Key
	}
	return keys, nil
}

// warnUntrustedKeyCopies flags public keys in the bucket that the platform did not
// publish to the caller. The chain was verified against the caller's keys only, so
// this is informational: such a key would never have been trusted.
func warnUntrustedKeyCopies(cmd *cobra.Command, fsys fs.FS, trusted auditarchive.KeySet) {
	copies, err := auditarchive.BucketKeyCopies(fsys)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(cmdutil.Notes(cmd), "warning: could not read the keys published in the bucket: %v\n", err)
		}
		return
	}
	for _, id := range auditarchive.UntrustedKeyCopies(copies, trusted) {
		fmt.Fprintf(cmdutil.Notes(cmd), "warning: the bucket holds key %s, which the platform did not publish to you; it was not trusted\n", id)
	}
}

// archiveReport is auditarchive.Report as `-o json` prints it.
type archiveReport struct {
	Manifests int      `json:"manifests"`
	Events    int      `json:"events"`
	Orphans   []string `json:"orphans"`
}
