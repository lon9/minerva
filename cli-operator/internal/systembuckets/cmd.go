// Package systembuckets implements `minerva-operator system-buckets ...`
// (ADR-0092): the Operator view of StoragePlatformAdminService, the
// trusted-system-service-only RPCs that let an internal service create its
// own system bucket, obtain scoped credentials for it, and expire old
// objects under a prefix.
package systembuckets

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// trustedOnlyNote is appended to the Long help of every command here.
const trustedOnlyNote = " Trusted system services only: the call succeeds only when the credential belongs to a registered " +
	"trusted system service; an Operator credential is refused with PermissionDenied. The bucket is always the caller's own " +
	"(sys-<service>-<purpose>); a service name cannot be chosen here."

// accessNames maps --access values to the DataAccess enum.
var accessNames = map[string]storagev1.DataAccess{
	"read":   storagev1.DataAccess_DATA_ACCESS_READ,
	"write":  storagev1.DataAccess_DATA_ACCESS_WRITE,
	"delete": storagev1.DataAccess_DATA_ACCESS_DELETE,
}

// NewCommand builds `minerva-operator system-buckets ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "system-buckets", Short: "Manage internal system buckets (trusted system services only, ADR-0092)"}
	root.AddCommand(
		newEnsureCommand(f),
		newCredentialsCommand(f),
		newExpirePrefixCommand(f),
	)
	return root
}

func newEnsureCommand(f *opfactory.Factory) *cobra.Command {
	var purpose string
	var versioning bool
	cmd := &cobra.Command{
		Use:   "ensure",
		Short: "Create the caller's system bucket for a purpose if it does not exist (idempotent)",
		Long: "Creates sys-<service>-<purpose> and prints its physical name. Purpose is lowercase letters and digits only. " +
			"Versioning, once enabled, cannot be turned off (ADR-0065)." + trustedOnlyNote,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			name, err := client.StoragePlatform.EnsureSystemBucket(cmd.Context(), purpose, versioning)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &storagev1.EnsureSystemBucketResponse{BucketName: name}, "Bucket %s is ready.\n", name)
		},
	}
	cmd.Flags().StringVar(&purpose, "purpose", "", "bucket purpose, lowercase letters and digits only, e.g. blobs (required)")
	cmd.Flags().BoolVar(&versioning, "versioning", false, "enable object versioning (cannot be disabled later)")
	cmd.MarkFlagRequired("purpose")
	return cmd
}

// credentialRow is the printed form of one set of bucket credentials.
type credentialRow struct {
	AccessKeyID     string `json:"accessKeyId" yaml:"accessKeyId"`
	SecretAccessKey string `json:"secretAccessKey" yaml:"secretAccessKey"`
	SessionToken    string `json:"sessionToken" yaml:"sessionToken"`
	PhysicalBucket  string `json:"physicalBucket" yaml:"physicalBucket"`
	S3Endpoint      string `json:"s3Endpoint" yaml:"s3Endpoint"`
	ExpireTime      string `json:"expireTime" yaml:"expireTime"`
}

var credentialColumns = []cmdutil.Column[credentialRow]{
	{Header: "ACCESS_KEY_ID", Value: func(r credentialRow) string { return r.AccessKeyID }},
	{Header: "SECRET_ACCESS_KEY", Value: func(r credentialRow) string { return r.SecretAccessKey }},
	{Header: "SESSION_TOKEN", Value: func(r credentialRow) string { return r.SessionToken }},
	{Header: "PHYSICAL_BUCKET", Value: func(r credentialRow) string { return r.PhysicalBucket }},
	{Header: "S3_ENDPOINT", Value: func(r credentialRow) string { return r.S3Endpoint }},
	{Header: "EXPIRATION", Value: func(r credentialRow) string { return r.ExpireTime }},
}

const secretWarning = "warning: the output below contains a secret access key and session token. Do not paste it into chat, " +
	"commit it, or leave it in a shared terminal; the credentials expire on their own."

func newCredentialsCommand(f *opfactory.Factory) *cobra.Command {
	var purpose string
	var accessValues []string
	cmd := &cobra.Command{
		Use:   "credentials",
		Short: "Issue short-lived credentials for the caller's own system bucket (prints a secret)",
		Long: "Returns temporary S3 credentials limited to the requested accesses (read, write, delete) on the caller's own bucket. " +
			"The output contains a secret: a warning is printed to stderr first." + trustedOnlyNote,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			accesses, err := parseAccesses(accessValues)
			if err != nil {
				return err
			}
			outFormat, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.StoragePlatform.GetSystemBucketCredentials(cmd.Context(), purpose, accesses...)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fmt.Fprintln(f.IOStreams.ErrOut, secretWarning)
			row := credentialRow{
				AccessKeyID:     resp.GetAccessKeyId(),
				SecretAccessKey: resp.GetSecretAccessKey(),
				SessionToken:    resp.GetSessionToken(),
				PhysicalBucket:  resp.GetPhysicalBucket(),
				S3Endpoint:      resp.GetS3Endpoint(),
				ExpireTime:      cmdutil.FormatTime(resp.GetExpireTime()),
			}
			return cmdutil.PrintOne(cmd.OutOrStdout(), outFormat, row, credentialColumns)
		},
	}
	cmd.Flags().StringVar(&purpose, "purpose", "", "bucket purpose the credentials are for (required)")
	cmd.Flags().StringSliceVar(&accessValues, "access", nil, "accesses to grant: read, write, delete (repeatable or comma-separated, required)")
	cmd.MarkFlagRequired("purpose")
	cmd.MarkFlagRequired("access")
	return cmd
}

// parseAccesses maps --access names to the enum. Empty is an error, and so
// is an unknown name, so a typo never silently grants less than asked.
func parseAccesses(values []string) ([]storagev1.DataAccess, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("--access must name at least one of: read, write, delete")
	}
	out := make([]storagev1.DataAccess, 0, len(values))
	for _, v := range values {
		access, ok := accessNames[strings.ToLower(strings.TrimSpace(v))]
		if !ok {
			return nil, fmt.Errorf("unknown access %q; valid accesses: read, write, delete", v)
		}
		out = append(out, access)
	}
	return out, nil
}

func newExpirePrefixCommand(f *opfactory.Factory) *cobra.Command {
	var purpose, prefix string
	var days int32
	cmd := &cobra.Command{
		Use:   "expire-prefix",
		Short: "Add a lifecycle rule that deletes objects under a prefix after N days (idempotent)",
		Long: "Adds an expiry rule for objects under prefix in the caller's own bucket, used to clean up leftovers of deleted " +
			"resources. The prefix must end in \"/\" and cannot be the whole bucket. The minimum granularity is one day." +
			trustedOnlyNote,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.StoragePlatform.ExpireSystemBucketPrefix(cmd.Context(), purpose, prefix, days); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &storagev1.ExpireSystemBucketPrefixResponse{}, "Objects under %q in the %s bucket expire after %d days.\n", prefix, purpose, days)
		},
	}
	cmd.Flags().StringVar(&purpose, "purpose", "", "bucket purpose (required)")
	cmd.Flags().StringVar(&prefix, "prefix", "", "object key prefix ending in \"/\" (required)")
	cmd.Flags().Int32Var(&days, "days", 0, "days until objects under the prefix expire, at least 1 (required)")
	cmd.MarkFlagRequired("purpose")
	cmd.MarkFlagRequired("prefix")
	cmd.MarkFlagRequired("days")
	return cmd
}
