package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// maxObjectBytes mirrors the server's limit on an object sent through the API,
// so that a large file is refused before it is read in full.
const maxObjectBytes = 256 << 10

var objectColumns = []cmdutil.Column[*storagev1.ObjectInfo]{
	{Header: "KEY", Value: func(o *storagev1.ObjectInfo) string { return o.Key }},
	{Header: "SIZE", Value: func(o *storagev1.ObjectInfo) string { return strconv.FormatInt(o.Size, 10) }},
	{Header: "UPDATED", Value: func(o *storagev1.ObjectInfo) string { return cmdutil.FormatTime(o.UpdateTime) }},
}

// newObjectsCommand builds `minerva buckets objects`.
func newObjectsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "objects",
		Short: "Read and write small objects (at most 256 KiB) without an S3 client",
		Long: "Reads and writes small objects (at most 256 KiB) through the API.\n" +
			"For larger objects, or to delete, use `minerva buckets credentials` with an S3 client.",
	}
	cmd.AddCommand(newObjectsListCommand(f), newObjectsGetCommand(f), newObjectsPutCommand(f))
	return cmd
}

func newObjectsListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, prefix string
	var limit int
	cmd := &cobra.Command{
		Use:   "list <bucket>",
		Short: "List the objects of a Bucket",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Storage.ListObjects(cmd.Context(), project, args[0], prefix), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, objectColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&prefix, "prefix", "", "only keys starting with this")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newObjectsGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, output string
	cmd := &cobra.Command{
		Use:   "get <bucket> <key>",
		Short: "Write an object's content to standard output or a file",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			object, err := client.Storage.GetObject(cmd.Context(), project, args[0], args[1])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			content := object.GetData()
			if _, ok := object.Content.(*storagev1.GetObjectResponse_Text); ok {
				content = []byte(object.GetText())
			}
			if output == "" {
				_, err = cmd.OutOrStdout().Write(content)
				return err
			}
			return os.WriteFile(output, content, 0o600)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&output, "file", "", "write to this file instead of standard output")
	return cmd
}

func newObjectsPutCommand(f *cmdutil.Factory) *cobra.Command {
	var project, file, contentType string
	cmd := &cobra.Command{
		Use:   "put <bucket> <key> --file <path>",
		Short: "Write a file, or standard input, to an object",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readObjectContent(file, f.IOStreams.In)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			object, err := client.Storage.PutObject(cmd.Context(), &storagev1.PutObjectRequest{
				ProjectId: project, BucketName: args[0], Key: args[1], ContentType: contentType,
				Content: &storagev1.PutObjectRequest_Data{Data: content},
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, object, "Wrote %d bytes to %q in bucket %q.\n", object.Size, object.Key, args[0])
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&file, "file", "", "file to upload, or - for standard input (required)")
	cmd.Flags().StringVar(&contentType, "content-type", "", "media type (default application/octet-stream)")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

// readObjectContent reads path, or stdin for "-", up to the limit.
func readObjectContent(path string, stdin io.Reader) (_ []byte, err error) {
	source := stdin
	if path != "-" {
		file, openErr := os.Open(path)
		if openErr != nil {
			return nil, openErr
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		source = file
	}
	content, err := io.ReadAll(io.LimitReader(source, maxObjectBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > maxObjectBytes {
		return nil, fmt.Errorf("the content is larger than %d bytes: use `minerva buckets credentials` with an S3 client", maxObjectBytes)
	}
	return content, nil
}
