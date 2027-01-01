package storage

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

var dataAccessByName = map[string]storagev1.DataAccess{
	"read":   storagev1.DataAccess_DATA_ACCESS_READ,
	"write":  storagev1.DataAccess_DATA_ACCESS_WRITE,
	"delete": storagev1.DataAccess_DATA_ACCESS_DELETE,
}

func parseAccesses(names []string) ([]storagev1.DataAccess, error) {
	accesses := make([]storagev1.DataAccess, 0, len(names))
	for _, name := range names {
		access, ok := dataAccessByName[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			return nil, fmt.Errorf("invalid access %q: must be one of read, write, delete", name)
		}
		accesses = append(accesses, access)
	}
	return accesses, nil
}

var credentialColumns = []cmdutil.Column[*storagev1.GetStorageCredentialsResponse]{
	{Header: "ACCESS_KEY_ID", Value: func(c *storagev1.GetStorageCredentialsResponse) string { return c.AccessKeyId }},
	{Header: "SECRET_ACCESS_KEY", Value: func(c *storagev1.GetStorageCredentialsResponse) string { return c.SecretAccessKey }},
	{Header: "SESSION_TOKEN", Value: func(c *storagev1.GetStorageCredentialsResponse) string { return c.SessionToken }},
	{Header: "EXPIRATION", Value: func(c *storagev1.GetStorageCredentialsResponse) string { return cmdutil.FormatTime(c.ExpireTime) }},
	{Header: "PHYSICAL_BUCKET", Value: func(c *storagev1.GetStorageCredentialsResponse) string { return c.PhysicalBucket }},
	{Header: "S3_ENDPOINT", Value: func(c *storagev1.GetStorageCredentialsResponse) string { return c.S3Endpoint }},
}

// shellSafe matches values that need no quoting in a POSIX shell.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// shellQuote makes v safe for `eval`: the values come from the server, so a
// metacharacter in one must reach the environment as data, never run as code.
func shellQuote(v string) string {
	if shellSafe.MatchString(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func newCredentialsCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var accessNames []string
	cmd := &cobra.Command{
		Use:   "credentials <name>",
		Short: "Issue temporary S3 credentials limited to a Bucket",
		Long: "Issues temporary S3 credentials (AWS STS form) limited to the Bucket and the requested accesses.\n" +
			"By default the credentials are printed as shell exports (use with eval); -o json|yaml prints them structured.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			accesses, err := parseAccesses(accessNames)
			if err != nil {
				return err
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			creds, err := client.Storage.GetStorageCredentials(cmd.Context(), project, args[0], accesses...)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			out := cmd.OutOrStdout()
			if format == "" || format == cmdutil.FormatTable {
				fmt.Fprintf(out, "# bucket %s, expires %s\n", creds.PhysicalBucket, cmdutil.FormatTime(creds.ExpireTime))
				fmt.Fprintf(out, "export AWS_ACCESS_KEY_ID=%s\n", shellQuote(creds.AccessKeyId))
				fmt.Fprintf(out, "export AWS_SECRET_ACCESS_KEY=%s\n", shellQuote(creds.SecretAccessKey))
				fmt.Fprintf(out, "export AWS_SESSION_TOKEN=%s\n", shellQuote(creds.SessionToken))
				if creds.S3Endpoint != "" {
					fmt.Fprintf(out, "export AWS_ENDPOINT_URL=%s\n", shellQuote(creds.S3Endpoint))
				}
				return nil
			}
			return cmdutil.PrintOne(out, format, creds, credentialColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringSliceVar(&accessNames, "access", []string{"read"}, "accesses to grant: read, write, delete (comma-separated)")
	return cmd
}
