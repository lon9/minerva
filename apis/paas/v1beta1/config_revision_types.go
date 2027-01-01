package v1beta1

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// LabelConfigName labels a ConfigRevision with the config it belongs to.
const LabelConfigName = "paas.dev/config-name"

// ConfigRevisionName is the ConfigRevision object name, and the value a
// Release's configRef takes.
func ConfigRevisionName(configName string, revision int32) string {
	return fmt.Sprintf("%s-%d", configName, revision)
}

// ConfigSecretName is the name of the immutable K8s Secret holding the values a
// revision's secretRefs resolved to.
func ConfigSecretName(configName string, revision int32) string {
	return "cfg-" + ConfigRevisionName(configName, revision)
}

// DatabaseCredentialKey names one value of a Database's connection credentials a
// ConfigRevision can expose as an environment variable.
// +kubebuilder:validation:Enum=uri;host;port;dbname;user;password;ca.crt
type DatabaseCredentialKey string

const (
	DatabaseKeyURI      DatabaseCredentialKey = "uri"
	DatabaseKeyHost     DatabaseCredentialKey = "host"
	DatabaseKeyPort     DatabaseCredentialKey = "port"
	DatabaseKeyDBName   DatabaseCredentialKey = "dbname"
	DatabaseKeyUser     DatabaseCredentialKey = "user"
	DatabaseKeyPassword DatabaseCredentialKey = "password"
	DatabaseKeyCACert   DatabaseCredentialKey = "ca.crt"
)

// DatabaseCredentialKeys lists every DatabaseCredentialKey.
var DatabaseCredentialKeys = []DatabaseCredentialKey{
	DatabaseKeyURI, DatabaseKeyHost, DatabaseKeyPort, DatabaseKeyDBName,
	DatabaseKeyUser, DatabaseKeyPassword, DatabaseKeyCACert,
}

// DatabaseAppSecretName is the CNPG-generated Secret holding a Database's owner
// credentials (uri, host, port, dbname, username, password).
func DatabaseAppSecretName(databaseID string) string { return databaseID + "-app" }

// DatabaseCASecretName is the CNPG-generated Secret holding the CA (ca.crt) that
// signs the Database's server certificate.
func DatabaseCASecretName(databaseID string) string { return databaseID + "-ca" }

// SecretSource returns the Secret name and key inside it that hold k for the
// Database databaseID. CNPG calls the user key "username".
func (k DatabaseCredentialKey) SecretSource(databaseID string) (secretName, secretKey string) {
	switch k {
	case DatabaseKeyCACert:
		return DatabaseCASecretName(databaseID), "ca.crt"
	case DatabaseKeyUser:
		return DatabaseAppSecretName(databaseID), "username"
	default:
		return DatabaseAppSecretName(databaseID), string(k)
	}
}

// DatabaseRef exposes one credential of a Database in the ConfigRevision's own
// Environment as the environment variable Name. The value is never copied: the
// Pod reads it from the Database's Secret through secretKeyRef, so it stays out
// of the CRD, the API and the control plane's storage (ADR-0117).
type DatabaseRef struct {
	// Name is the environment variable the value is exposed as.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// DatabaseID is the id of a Database in the same Environment.
	// +kubebuilder:validation:MinLength=1
	DatabaseID string                `json:"databaseID"`
	Key        DatabaseCredentialKey `json:"key"`
}

// KVCredentialKey names one value of a KVStore's connection Secret a ConfigRevision can expose
// as an environment variable. The names are the keys of that Secret (pkg/kvsecret).
// +kubebuilder:validation:Enum=uri;host;port;password;ca.crt
type KVCredentialKey string

const (
	KVKeyURI      KVCredentialKey = "uri"
	KVKeyHost     KVCredentialKey = "host"
	KVKeyPort     KVCredentialKey = "port"
	KVKeyPassword KVCredentialKey = "password"
	KVKeyCACert   KVCredentialKey = "ca.crt"
)

// KVCredentialKeys lists every KVCredentialKey.
var KVCredentialKeys = []KVCredentialKey{KVKeyURI, KVKeyHost, KVKeyPort, KVKeyPassword, KVKeyCACert}

// KVConnSecretName is the Secret kv-admin writes with a KVStore's connection values
// (host, port, password, uri, ca.crt). It equals pkg/kvsecret.ConnSecretName.
func KVConnSecretName(kvID string) string { return kvID + "-conn" }

// KVRef exposes one value of a KVStore in the ConfigRevision's own Environment as the
// environment variable Name. As with DatabaseRef the value is never copied: the Pod reads it
// from the KVStore's connection Secret through secretKeyRef, so it stays out of the CRD, the
// API and the control plane's storage.
type KVRef struct {
	// Name is the environment variable the value is exposed as.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// KVID is the id of a KVStore in the same Environment.
	// +kubebuilder:validation:MinLength=1
	KVID string          `json:"kvID"`
	Key  KVCredentialKey `json:"key"`
}

// SecretRef exposes one version of a Secret Service secret of the same Project as the
// environment variable Name (ADR-0153). The value is read once, when the revision is created
// and with the creator's own permission, and copied into the K8s Secret SecretName.
type SecretRef struct {
	// Name is the environment variable the value is exposed as.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// Secret is the name of the secret.
	// +kubebuilder:validation:MinLength=1
	Secret string `json:"secret"`
	// Version is the version number; "latest" cannot be referenced.
	// +kubebuilder:validation:Minimum=1
	Version int32 `json:"version"`
}

// ConfigRevisionSpec is one immutable version of an Environment-scoped config
// (ADR-0078). An update is a new revision; a Release pins one by name through
// its configRef, so a Rollback restores the configuration too.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.secretRefs) || size(self.secretRefs) == 0 || has(self.secretName)",message="secretName is required when secretRefs is set"
type ConfigRevisionSpec struct {
	// ConfigName groups the revisions of one config.
	// +kubebuilder:validation:MinLength=1
	ConfigName string `json:"configName"`

	// Revision increases monotonically per config; the server assigns it.
	// +kubebuilder:validation:Minimum=1
	Revision int32 `json:"revision"`

	// Data holds the non-secret values.
	Data map[string]string `json:"data,omitempty"`

	// SecretName names the immutable K8s Secret holding the values SecretRefs
	// resolved to. The values themselves never appear in the CRD.
	SecretName string `json:"secretName,omitempty"`

	// SecretRefs expose Secret Service secrets (see SecretRef).
	// +listType=map
	// +listMapKey=name
	SecretRefs []SecretRef `json:"secretRefs,omitempty"`

	// DatabaseRefs expose Database credentials by reference (see DatabaseRef).
	// +listType=map
	// +listMapKey=name
	DatabaseRefs []DatabaseRef `json:"databaseRefs,omitempty"`

	// KVRefs expose KVStore connection values by reference (see KVRef).
	// +listType=map
	// +listMapKey=name
	KVRefs []KVRef `json:"kvRefs,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced

// ConfigRevision is an immutable version of an Environment's config.
type ConfigRevision struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec ConfigRevisionSpec `json:"spec,omitempty"`
}

// +kubebuilder:object:root=true

// ConfigRevisionList contains a list of ConfigRevision.
type ConfigRevisionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ConfigRevision `json:"items"`
}

func init() {
	register(&ConfigRevision{}, &ConfigRevisionList{})
}
