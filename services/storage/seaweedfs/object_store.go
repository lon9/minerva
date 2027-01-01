package seaweedfs

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/lon9/minerva/services/storage"
)

// ObjectStore implements storage.ObjectStore over the S3 API of one gateway.
// It holds no key of its own: every call uses the credentials it is given.
type ObjectStore struct {
	endpoint string
}

var _ storage.ObjectStore = (*ObjectStore)(nil)

// NewObjectStore builds an ObjectStore for the gateway at endpoint.
func NewObjectStore(endpoint string) *ObjectStore {
	return &ObjectStore{endpoint: endpoint}
}

func (o *ObjectStore) client(c storage.Credentials) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(o.endpoint),
		Region:       region,
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(c.AccessKeyID, c.SecretAccessKey, c.SessionToken),
	})
}

// PutObject writes content under key, as a new version if the key exists.
func (o *ObjectStore) PutObject(ctx context.Context, creds storage.Credentials, key, contentType string, content []byte) error {
	_, err := o.client(creds).PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(creds.PhysicalBucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
		Body:        bytes.NewReader(content),
	})
	if err != nil {
		return fmt.Errorf("seaweedfs: put object in %q: %w", creds.PhysicalBucket, err)
	}
	return nil
}

// GetObject reads the latest version under key.
func (o *ObjectStore) GetObject(ctx context.Context, creds storage.Credentials, key string, maxBytes int64) (storage.Object, error) {
	out, err := o.client(creds).GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(creds.PhysicalBucket), Key: aws.String(key)})
	if hasErrorCode(err, "NoSuchKey") {
		return storage.Object{}, storage.ErrObjectNotFound
	}
	if err != nil {
		return storage.Object{}, fmt.Errorf("seaweedfs: get object from %q: %w", creds.PhysicalBucket, err)
	}
	defer out.Body.Close()
	if aws.ToInt64(out.ContentLength) > maxBytes {
		return storage.Object{}, storage.ErrObjectTooLarge
	}
	// One byte more than allowed tells a longer body from a full one, should
	// the length header be missing.
	content, err := io.ReadAll(io.LimitReader(out.Body, maxBytes+1))
	if err != nil {
		return storage.Object{}, fmt.Errorf("seaweedfs: read object from %q: %w", creds.PhysicalBucket, err)
	}
	if int64(len(content)) > maxBytes {
		return storage.Object{}, storage.ErrObjectTooLarge
	}
	return storage.Object{
		ObjectInfo:  storage.ObjectInfo{Key: key, Size: int64(len(content)), UpdateTime: aws.ToTime(out.LastModified)},
		ContentType: aws.ToString(out.ContentType),
		Content:     content,
	}, nil
}

// ListObjects returns one page of the keys under prefix; the page token is the
// gateway's continuation token.
func (o *ObjectStore) ListObjects(ctx context.Context, creds storage.Credentials, prefix, pageToken string, limit int) ([]storage.ObjectInfo, string, error) {
	input := &s3.ListObjectsV2Input{Bucket: aws.String(creds.PhysicalBucket), MaxKeys: aws.Int32(int32(limit))}
	if prefix != "" {
		input.Prefix = aws.String(prefix)
	}
	if pageToken != "" {
		input.ContinuationToken = aws.String(pageToken)
	}
	out, err := o.client(creds).ListObjectsV2(ctx, input)
	if err != nil {
		return nil, "", fmt.Errorf("seaweedfs: list objects of %q: %w", creds.PhysicalBucket, err)
	}
	objects := make([]storage.ObjectInfo, len(out.Contents))
	for i, c := range out.Contents {
		objects[i] = storage.ObjectInfo{Key: aws.ToString(c.Key), Size: aws.ToInt64(c.Size), UpdateTime: aws.ToTime(c.LastModified)}
	}
	next := ""
	if aws.ToBool(out.IsTruncated) {
		next = aws.ToString(out.NextContinuationToken)
	}
	return objects, next, nil
}
