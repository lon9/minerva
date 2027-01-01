package main

import (
	"fmt"
	"net/url"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

// buildCellClient makes the STS issuer, the object store and the system-bucket S3 client of one
// StorageCell. storage-admin reads only the STS trio of the credentials
// Secret. Like the single-backend wiring before it, the same gateway and keys
// serve both STS and the S3 calls that create system buckets.
func buildCellClient(spec paasv1beta1.StorageCellSpec, secret map[string][]byte) (storage.CellClient, error) {
	access := string(secret[storage.CellSecretKeySTSAccessKey])
	secretKey := string(secret[storage.CellSecretKeySTSSecretKey])
	role := string(secret[storage.CellSecretKeySTSRoleARN])
	if access == "" || secretKey == "" || role == "" {
		return storage.CellClient{}, fmt.Errorf("credentials secret needs %q, %q and %q",
			storage.CellSecretKeySTSAccessKey, storage.CellSecretKeySTSSecretKey, storage.CellSecretKeySTSRoleARN)
	}
	if err := validatePublicS3Endpoint(spec.PublicS3Endpoint); err != nil {
		return storage.CellClient{}, err
	}
	system, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: spec.STSEndpoint, AccessKey: access, SecretKey: secretKey})
	if err != nil {
		return storage.CellClient{}, fmt.Errorf("build system bucket backend: %w", err)
	}
	issuer, err := seaweedfs.NewSTSIssuer(seaweedfs.STSConfig{Endpoint: spec.STSEndpoint, AccessKey: access, SecretKey: secretKey, RoleARN: role})
	if err != nil {
		return storage.CellClient{}, fmt.Errorf("build sts issuer: %w", err)
	}
	return storage.CellClient{System: system, Issuer: issuer, Objects: seaweedfs.NewObjectStore(spec.STSEndpoint), PublicS3Endpoint: spec.PublicS3Endpoint}, nil
}

// validatePublicS3Endpoint accepts an http(s) origin. A path or query would be
// silently dropped by S3 clients that append the bucket and key, so a cell
// that has one is rejected instead of handing tenants a broken endpoint.
func validatePublicS3Endpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("storage cell publicS3Endpoint %q must be an http(s) origin such as https://s3.example.com (no path or query)", raw)
	}
	return nil
}
