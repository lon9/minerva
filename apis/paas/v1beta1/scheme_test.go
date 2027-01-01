package v1beta1

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
)

func TestAddToScheme_registersEveryKindOfTheGroup(t *testing.T) {
	// Arrange
	scheme := runtime.NewScheme()
	kinds := []string{
		"Application", "ApplicationList", "Bucket", "BucketList", "Build", "BuildList",
		"ConfigRevision", "ConfigRevisionList", "CustomDomain", "CustomDomainList",
		"Database", "DatabaseList", "Environment", "EnvironmentList",
		"Function", "FunctionList", "FunctionVersion", "FunctionVersionList",
		"GitCredential", "GitCredentialList", "GitHubInstallation", "GitHubInstallationList",
		"Job", "JobList", "KVStore", "KVStoreList", "Release", "ReleaseList", "StorageCell", "StorageCellList",
	}

	// Act
	err := AddToScheme(scheme)

	// Assert
	if err != nil {
		t.Fatalf("AddToScheme: %v", err)
	}
	for _, kind := range kinds {
		if !scheme.Recognizes(GroupVersion.WithKind(kind)) {
			t.Errorf("kind %s is not registered in %s", kind, GroupVersion)
		}
	}
}
