package database

import (
	"context"
	"fmt"

	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
)

// Annotations that mark a StorageClass as the cluster default. The beta one is still honoured
// by Kubernetes and by older provisioners.
const (
	defaultClassAnnotation     = "storageclass.kubernetes.io/is-default-class"
	defaultClassBetaAnnotation = "storageclass.beta.kubernetes.io/is-default-class"
)

// requireVolumeExpansion fails with ErrStorageNotExpandable unless the StorageClass the
// Databases are provisioned from can grow a bound volume in place. CNPG would otherwise accept
// the larger size and leave the PVCs stuck (docs/design/database-service-design.md 7.4); dev's local-path
// class is the usual case.
func (s *Service) requireVolumeExpansion(ctx context.Context) error {
	class, err := s.provisioningClass(ctx)
	if err != nil {
		return err
	}
	if class == nil {
		return fmt.Errorf("%w: no storage class to provision databases from", ErrStorageNotExpandable)
	}
	if class.AllowVolumeExpansion == nil || !*class.AllowVolumeExpansion {
		return fmt.Errorf("%w: %s", ErrStorageNotExpandable, class.Name)
	}
	return nil
}

// provisioningClass is the configured class, or else the cluster's default one; nil when there
// is none.
func (s *Service) provisioningClass(ctx context.Context) (*storagev1.StorageClass, error) {
	if s.storageClass != "" {
		var class storagev1.StorageClass
		err := s.client.Get(ctx, types.NamespacedName{Name: s.storageClass}, &class)
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("database: get storage class %s: %w", s.storageClass, err)
		}
		return &class, nil
	}
	var classes storagev1.StorageClassList
	if err := s.client.List(ctx, &classes); err != nil {
		return nil, fmt.Errorf("database: list storage classes: %w", err)
	}
	for i := range classes.Items {
		annotations := classes.Items[i].Annotations
		if annotations[defaultClassAnnotation] == "true" || annotations[defaultClassBetaAnnotation] == "true" {
			return &classes.Items[i], nil
		}
	}
	return nil, nil
}
