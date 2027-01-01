package main

import (
	"fmt"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

// buildCellClient makes the S3 management client of one StorageCell from its
// spec and credentials Secret. storage-controller reads only the S3 key pair.
func buildCellClient(spec paasv1beta1.StorageCellSpec, secret map[string][]byte) (storage.CellClient, error) {
	access := string(secret[storage.CellSecretKeyS3AccessKey])
	secretKey := string(secret[storage.CellSecretKeyS3SecretKey])
	if access == "" || secretKey == "" {
		return storage.CellClient{}, fmt.Errorf("credentials secret needs %q and %q", storage.CellSecretKeyS3AccessKey, storage.CellSecretKeyS3SecretKey)
	}
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: spec.S3Endpoint, AccessKey: access, SecretKey: secretKey})
	if err != nil {
		return storage.CellClient{}, err
	}
	return storage.CellClient{Backend: backend, Usage: backend, PublicS3Endpoint: spec.PublicS3Endpoint}, nil
}
