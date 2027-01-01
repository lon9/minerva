// Package s3util holds the S3 client construction and error helpers shared by
// the services that talk to the platform's S3-compatible object store.
package s3util

import (
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// NewClient builds a path-style client for an S3-compatible endpoint using
// static (optionally session-scoped) credentials.
func NewClient(endpoint, region, accessKeyID, secretAccessKey, sessionToken string, optFns ...func(*s3.Options)) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint),
		Region:       region,
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, sessionToken),
		// S3-compatible stores do not all accept the default CRC32 trailer.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	}, optFns...)
}

// HasErrorCode reports whether err is an S3 API error carrying one of codes.
func HasErrorCode(err error, codes ...string) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	for _, c := range codes {
		if apiErr.ErrorCode() == c {
			return true
		}
	}
	return false
}
