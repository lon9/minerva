package pubsub

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/pkg/natsinbox"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// credsFileMode keeps a .creds file (it embeds the NKey seed) private to the
// current user.
const credsFileMode = 0o600

func newCredentialsCommand(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "credentials",
		Short: "Issue and revoke NATS credentials for publishing and consuming",
	}
	cmd.AddCommand(newCredentialsIssueCommand(f), newCredentialsRevokeCommand(f))
	return cmd
}

func newCredentialsIssueCommand(f *cmdutil.Factory) *cobra.Command {
	var project, topic, subscription, subscriptionTopic, publicKey, outPath string
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "issue",
		Short: "Issue a short-lived NATS credential limited to one Topic (publish) or one Subscription (consume)",
		Long: `Issue a short-lived NATS credential limited to one Topic (--topic, publish only)
or one Subscription (--subscription, consume and ack only).

Without --public-key a fresh NKey pair is generated locally and the output is
a NATS .creds file (JWT plus the private seed) that nats clients accept
directly. The seed never leaves this machine.

The credential only lets the client receive replies on its own inbox
(_INBOX.<public key>, printed as "Inbox prefix"). Connect with that inbox
prefix, e.g. nats.CustomInboxPrefix(...) in nats.go or --inbox-prefix in the
nats CLI; the client default _INBOX.> is refused. With --public-key only the JWT
is printed; the matching private key stays with you.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if (topic == "") == (subscription == "") {
				return errors.New("specify exactly one of --topic and --subscription")
			}
			if subscriptionTopic != "" && subscription == "" {
				return errors.New("--subscription-topic only applies together with --subscription")
			}
			req := &pubsubv1.IssueCredentialsRequest{ProjectId: project, TtlSeconds: int64(ttl / time.Second)}
			if topic != "" {
				req.Role = pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER
			} else {
				req.Role = pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER
			}

			var seed []byte
			if publicKey == "" {
				kp, err := nkeys.CreateUser()
				if err != nil {
					return fmt.Errorf("generate NKey: %w", err)
				}
				if seed, err = kp.Seed(); err != nil {
					return fmt.Errorf("read NKey seed: %w", err)
				}
				if publicKey, err = kp.PublicKey(); err != nil {
					return fmt.Errorf("read NKey public key: %w", err)
				}
			}
			req.UserPublicKey = publicKey

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if topic != "" {
				id, err := resolveTopic(cmd.Context(), client.PubSub, project, topic)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				req.Target = &pubsubv1.IssueCredentialsRequest_TopicId{TopicId: id}
			} else {
				id, err := resolveSubscription(cmd.Context(), client.PubSub, project, subscriptionTopic, subscription)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				req.Target = &pubsubv1.IssueCredentialsRequest_SubscriptionId{SubscriptionId: id}
			}

			resp, err := client.PubSub.IssueCredentials(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			body := []byte(resp.UserJwt + "\n")
			if seed != nil {
				if body, err = jwt.FormatUserConfig(resp.UserJwt, seed); err != nil {
					return fmt.Errorf("format creds file: %w", err)
				}
			}
			if outPath != "" {
				if err := os.WriteFile(outPath, body, credsFileMode); err != nil {
					return fmt.Errorf("write %s: %w", outPath, err)
				}
				// WriteFile keeps the mode of an existing file.
				if err := os.Chmod(outPath, credsFileMode); err != nil {
					return fmt.Errorf("chmod %s: %w", outPath, err)
				}
			} else if _, err := cmd.OutOrStdout().Write(body); err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Server: %s\nInbox prefix: %s\nExpires: %s\n", resp.ServerUrl, natsinbox.Prefix(publicKey), cmdutil.FormatTime(resp.ExpireTime))
			return nil
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().StringVar(&topic, "topic", "", "Topic (name or id) to publish to")
	cmd.Flags().StringVar(&subscription, "subscription", "", "Subscription (name or id) to consume from")
	cmd.Flags().StringVar(&subscriptionTopic, "subscription-topic", "", "Topic (name or id) holding --subscription; only needed when that name exists in more than one Topic")
	cmd.Flags().StringVar(&publicKey, "public-key", "", "NKey user public key (starts with U); omit to generate a key pair and get a .creds file")
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "credential lifetime, e.g. 1h (0 = platform default; maximum 24h)")
	cmd.Flags().StringVar(&outPath, "out", "", "write the credential to this file (mode 0600) instead of stdout")
	return cmd
}

func newCredentialsRevokeCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "revoke <public-key>",
		Short: "Revoke every credential issued so far to an NKey user public key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.PubSub.RevokeCredentials(cmd.Context(), project, args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &pubsubv1.RevokeCredentialsResponse{}, "Revoked credentials of %s.\n", args[0])
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}
