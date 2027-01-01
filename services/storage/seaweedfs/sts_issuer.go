package seaweedfs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/lon9/minerva/services/storage"
)

// roleSessionName labels every session the Storage Service opens. Tenants are
// told apart by the session policy, not the name.
const roleSessionName = "minerva-storage"

// STSConfig locates SeaweedFS's STS endpoint and names the role to assume. The
// credentials are the Storage Service's own long-lived ones (ADR-0066).
type STSConfig struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	RoleARN   string
}

func (c STSConfig) validate() error {
	switch {
	case c.Endpoint == "":
		return errors.New("seaweedfs: sts endpoint must not be empty")
	case c.AccessKey == "":
		return errors.New("seaweedfs: sts access key must not be empty")
	case c.SecretKey == "":
		return errors.New("seaweedfs: sts secret key must not be empty")
	case c.RoleARN == "":
		return errors.New("seaweedfs: sts role arn must not be empty")
	}
	return nil
}

// STSIssuer implements storage.CredentialIssuer with a plain AssumeRole call
// (not AssumeRoleWithWebIdentity, ADR-0066).
type STSIssuer struct {
	client  *sts.Client
	roleARN string
}

var _ storage.CredentialIssuer = (*STSIssuer)(nil)

// NewSTSIssuer builds an STSIssuer for the given gateway.
func NewSTSIssuer(cfg STSConfig) (*STSIssuer, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	client := sts.New(sts.Options{
		BaseEndpoint: aws.String(cfg.Endpoint),
		Region:       region,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
	})
	return &STSIssuer{client: client, roleARN: cfg.RoleARN}, nil
}

// AssumeRole opens a session on the configured role narrowed by sessionPolicy.
// The effective permissions are the intersection of the role and the policy,
// so the policy can only ever reduce what the role allows.
func (i *STSIssuer) AssumeRole(ctx context.Context, sessionPolicy string, lifetime time.Duration) (storage.Credentials, error) {
	out, err := i.client.AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn:         aws.String(i.roleARN),
		RoleSessionName: aws.String(roleSessionName),
		Policy:          aws.String(sessionPolicy),
		DurationSeconds: aws.Int32(int32(lifetime / time.Second)),
	})
	if err != nil {
		return storage.Credentials{}, fmt.Errorf("seaweedfs: assume role %q: %w", i.roleARN, err)
	}
	c := out.Credentials
	if c == nil || c.AccessKeyId == nil || c.SecretAccessKey == nil || c.SessionToken == nil || c.Expiration == nil {
		return storage.Credentials{}, errors.New("seaweedfs: assume role returned incomplete credentials")
	}
	return storage.Credentials{
		AccessKeyID:     aws.ToString(c.AccessKeyId),
		SecretAccessKey: aws.ToString(c.SecretAccessKey),
		SessionToken:    aws.ToString(c.SessionToken),
		Expiration:      aws.ToTime(c.Expiration),
	}, nil
}
