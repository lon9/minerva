package function

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
)

// Limits of an inline source (ADR-0114). The server enforces them too; checking
// here only saves the round trip and gives a message that names the file.
const (
	maxInlineFiles      = 16
	maxInlineTotalBytes = 64 * 1024
)

// skippedDirs are not uploaded: dependencies are installed by the build.
var skippedDirs = map[string]bool{".git": true, "node_modules": true}

// readSourceDir reads the regular files under dir as an inline source, sorted
// by path. A symlink is an error rather than a silent skip or a followed link,
// so a file outside dir can never be uploaded by accident.
func readSourceDir(dir string) ([]*buildv1.InlineFile, error) {
	var files []*buildv1.InlineFile
	total := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file (symlinks and special files cannot be uploaded)", rel)
		}
		if len(files) == maxInlineFiles {
			return fmt.Errorf("more than %d files; only small functions can be uploaded (dependencies are installed by the build)", maxInlineFiles)
		}
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !utf8.Valid(content) || strings.ContainsRune(string(content), 0) {
			return fmt.Errorf("%s is not UTF-8 text", rel)
		}
		total += len(content)
		if total > maxInlineTotalBytes {
			return fmt.Errorf("the files exceed %d KiB in total", maxInlineTotalBytes/1024)
		}
		files = append(files, &buildv1.InlineFile{Path: rel, Content: string(content)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read --source-dir: %w", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("read --source-dir: no files found in %s", dir)
	}
	return files, nil
}

func newSourceCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "source",
		Short: "Show the source of an inline-deployed version",
	}
	cmd.AddCommand(newSourceGetCommand(f))
	return cmd
}

func newSourceGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, version, outDir string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Print or save the files a version was deployed from",
		Long: "Print the files of a version that was deployed with --source-dir (or the Console editor), each under its path.\n" +
			"Without --version it shows the version the Function runs. --out-dir writes the files into a directory instead.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveFunction(cmd.Context(), client.Function, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			src, err := client.Function.GetFunctionSource(cmd.Context(), project, environment, id, version)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if outDir != "" {
				if err := writeSourceFiles(outDir, src.GetFiles()); err != nil {
					return err
				}
				return cmdutil.PrintResult(cmd, src, "Wrote %d files of version %s to %s.\n", len(src.GetFiles()), src.GetFunctionVersionId(), outDir)
			}
			if cmdutil.Structured(cmd) {
				return cmdutil.PrintDocument(cmd, src)
			}
			out := cmd.OutOrStdout()
			for _, file := range src.GetFiles() {
				fmt.Fprintf(out, "==> %s <==\n%s\n", file.GetPath(), file.GetContent())
			}
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&version, "version", "", "FunctionVersion ID (default: the version the Function runs)")
	cmd.Flags().StringVar(&outDir, "out-dir", "", "write the files into this directory instead of printing them")
	return cmd
}

// writeSourceFiles writes the files under dir. Every path is checked before the
// first write, so a path that would leave dir (from a misbehaving server or
// proxy) writes nothing at all.
func writeSourceFiles(dir string, files []*buildv1.InlineFile) error {
	for _, file := range files {
		p := file.GetPath()
		if p == "" || path.IsAbs(p) || strings.Contains(p, `\`) || !fs.ValidPath(p) {
			return fmt.Errorf("refusing to write %q: the path is not relative to --out-dir", p)
		}
	}
	for _, file := range files {
		target := filepath.Join(dir, filepath.FromSlash(file.GetPath()))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(file.GetContent()), 0o644); err != nil {
			return err
		}
	}
	return nil
}
