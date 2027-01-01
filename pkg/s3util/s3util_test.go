package s3util

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/smithy-go"
)

func TestHasErrorCode(t *testing.T) {
	apiErr := &smithy.GenericAPIError{Code: "NoSuchKey"}
	wrapped := fmt.Errorf("get: %w", apiErr)
	if !HasErrorCode(wrapped, "NoSuchBucket", "NoSuchKey") {
		t.Error("wrapped NoSuchKey should match")
	}
	if HasErrorCode(wrapped, "NoSuchBucket") {
		t.Error("NoSuchKey should not match NoSuchBucket")
	}
	if HasErrorCode(errors.New("plain"), "NoSuchKey") {
		t.Error("non-API error should not match")
	}
	if HasErrorCode(nil, "NoSuchKey") {
		t.Error("nil should not match")
	}
}

func TestNewClient(t *testing.T) {
	c := NewClient("http://s3.example:8333", "us-east-1", "ak", "sk", "tok")
	o := c.Options()
	if aws.ToString(o.BaseEndpoint) != "http://s3.example:8333" || o.Region != "us-east-1" || !o.UsePathStyle {
		t.Errorf("unexpected options: %+v", o)
	}
	if o.RequestChecksumCalculation != aws.RequestChecksumCalculationWhenRequired {
		t.Error("checksum calculation should be WhenRequired")
	}
}
