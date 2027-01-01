package join

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// What join writes on the nodes of a k3s cluster. The paths are k3s' own
// (the production counterpart is deploy/infra/vultr/wire).
const (
	k3sDir        = "/etc/rancher/k3s"
	k3sConfigFile = k3sDir + "/config.yaml"
	k3sDropInDir  = k3sDir + "/config.yaml.d"
	trustDropIn   = "90-minerva-trust.yaml"
	authFile      = k3sDir + "/platform-auth.yaml"
	// registriesFile gives containerd the credential of our private images.
	registriesFile = k3sDir + "/registries.yaml"
	// certsDir is where k3s' containerd looks for per-registry hosts.toml.
	certsDir = "/var/lib/rancher/k3s/agent/etc/containerd/certs.d"
	// cacheNodePort is registry-cache's service.nodePort (deploy/helm/registry-cache).
	cacheNodePort = 30501
	// providerDir is where k3s' kubelet looks for credential providers.
	providerDir     = "/var/lib/rancher/credentialprovider"
	providerConfig  = providerDir + "/config.yaml"
	providerProgram = providerDir + "/bin/registry-credential-provider"
	// appliedFile holds the digest of the files a node restarted with. It is
	// written after the restart, so that a failed one is retried.
	appliedFile = k3sDir + "/minerva-applied"

	// managedHeader marks the files join may overwrite.
	managedHeader = "# Written by minerva-operator clusters join.\n"

	trustArgument = "authentication-config=" + authFile
	apiserverArgs = "kube-apiserver-arg"
	// pullAudience is iam-admin's workloadIdentity.pullAudience.
	pullAudience = "minerva-registry-pull"
)

// nodeFile is one file of a node.
type nodeFile struct {
	path    string
	mode    string
	content []byte
}

func managedYAML(path, mode string, document any) (nodeFile, error) {
	raw, err := yaml.Marshal(document)
	if err != nil {
		return nodeFile{}, fmt.Errorf("render %s: %w", path, err)
	}
	return nodeFile{path: path, mode: mode, content: append([]byte(managedHeader), raw...)}, nil
}

type yamlMap = map[string]any

// authenticationFile makes the apiserver trust the Platform's ServiceAccount
// tokens for the cluster's own audience (ADR-0147 section 5). The user is
// "platform:" + sub, which workload-rbac binds.
func authenticationFile(issuer, discoveryURL, ca, audience string) (nodeFile, error) {
	return managedYAML(authFile, "600", yamlMap{
		"apiVersion": "apiserver.config.k8s.io/v1",
		"kind":       "AuthenticationConfiguration",
		"jwt": []any{yamlMap{
			"issuer": yamlMap{"url": issuer, "discoveryURL": discoveryURL, "certificateAuthority": ca,
				"audiences": []string{audience}},
			"claimMappings": yamlMap{"username": yamlMap{"claim": "sub", "prefix": "platform:"}},
		}},
	})
}

// trustDropInFile appends the argument: without "+", k3s would take this list
// in place of the one it has.
func trustDropInFile() (nodeFile, error) {
	return managedYAML(k3sDropInDir+"/"+trustDropIn, "600", yamlMap{apiserverArgs + "+": []string{trustArgument}})
}

// credentialProviderConfig has the kubelet pull tenant images from the
// Platform's registry with the Pod's own token (ADR-0132).
func credentialProviderConfig(platformDomain string) (nodeFile, error) {
	return managedYAML(providerConfig, "600", yamlMap{
		"apiVersion": "kubelet.config.k8s.io/v1",
		"kind":       "CredentialProviderConfig",
		"providers": []any{yamlMap{
			"name":                 path.Base(providerProgram),
			"apiVersion":           "credentialprovider.kubelet.k8s.io/v1",
			"matchImages":          []string{"registry." + platformDomain},
			"defaultCacheDuration": "5m",
			"tokenAttributes": yamlMap{"serviceAccountTokenAudience": pullAudience, "cacheType": "Token",
				"requireServiceAccount": true},
		}},
	})
}

// registriesConfig holds credentials alone and no mirror, so that every other
// registry is pulled from as before.
func registriesConfig(host, username, token string) (nodeFile, error) {
	return managedYAML(registriesFile, "600",
		yamlMap{"configs": yamlMap{host: yamlMap{"auth": yamlMap{"username": username, "password": token}}}})
}

// cacheMirrorFile sends the Platform registry's pulls to the cluster's cache
// zot first (ADR-0151). The node reaches it on its own loopback NodePort,
// since a node cannot resolve cluster DNS. If the cache is down or answers
// 401/404, containerd falls back to the upstream named by server.
func cacheMirrorFile(platformDomain string) nodeFile {
	host := "registry." + platformDomain
	content := fmt.Sprintf("%sserver = \"https://%s\"\n\n[host.\"http://127.0.0.1:%d\"]\n  capabilities = [\"pull\", \"resolve\"]\n",
		managedHeader, host, cacheNodePort)
	return nodeFile{path: certsDir + "/" + host + "/hosts.toml", mode: "644", content: []byte(content)}
}

// k3sConfigDocument is one of the files k3s reads its settings from.
type k3sConfigDocument struct {
	path    string
	content []byte
}

// apiserverTrust reads the files k3s reads, in its order: config.yaml, then
// the drop-ins by name, where a key replaces what came before and "key+"
// appends to it. It says whether the argument is set without join's drop-in,
// and refuses settings the drop-in would collide with. config.yaml holds the
// cluster's token, so an error names a file and a flag, never a value.
func apiserverTrust(documents []k3sConfigDocument) (alreadySet bool, err error) {
	var arguments []string
	var problems []error
	for _, document := range documents {
		if path.Base(document.path) == trustDropIn {
			continue
		}
		var settings map[string]any
		if err := yaml.NewDecoder(bytes.NewReader(document.content)).Decode(&settings); err != nil && len(bytes.TrimSpace(document.content)) > 0 {
			problems = append(problems, fmt.Errorf("%s cannot be read as YAML", document.path))
			continue
		}
		replaced, replaces := settings[apiserverArgs]
		added := argumentList(settings[apiserverArgs+"+"])
		for _, argument := range slices.Concat(argumentList(replaced), added) {
			problems = append(problems, conflictingArgument(document.path, argument))
		}
		inDropIns := path.Dir(document.path) != k3sDir && path.Base(path.Dir(document.path)) == path.Base(k3sDropInDir)
		if replaces && inDropIns && path.Base(document.path) > trustDropIn {
			problems = append(problems, fmt.Errorf("%s sets %s after %s and would replace its argument: write it as %s+",
				document.path, apiserverArgs, trustDropIn, apiserverArgs))
		}
		if replaces {
			arguments = argumentList(replaced)
		}
		arguments = append(arguments, added...)
	}
	if err := errors.Join(problems...); err != nil {
		return false, err
	}
	return slices.ContainsFunc(arguments, func(a string) bool { return strings.TrimPrefix(a, "--") == trustArgument }), nil
}

// commandLineTrust is apiserverTrust for the arguments of the unit's ExecStart,
// as `systemctl show` prints it: k3s appends them to those of its files. It may
// hold the cluster's token.
func commandLineTrust(unit, execStart string) (alreadySet bool, err error) {
	const argFlag = "--" + apiserverArgs
	source := "the command line of the unit " + unit
	tokens := strings.Fields(execStart)
	for i := range tokens {
		tokens[i] = strings.Trim(tokens[i], `"'`)
	}
	var problems []error
	for i, token := range tokens {
		argument, inline := strings.CutPrefix(token, argFlag+"=")
		switch {
		case token == "--config" || token == "-c" || strings.HasPrefix(token, "--config="):
			problems = append(problems, fmt.Errorf("%s sets --config, so k3s reads other files than join looks at", source))
			continue
		case token == argFlag && i+1 < len(tokens):
			argument = tokens[i+1]
		case !inline:
			continue
		}
		problems = append(problems, conflictingArgument(source, argument))
		alreadySet = alreadySet || strings.TrimPrefix(argument, "--") == trustArgument
	}
	return alreadySet, errors.Join(problems...)
}

// argumentList reads a value k3s takes as a list: a list or one string.
func argumentList(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var list []string
		for _, item := range v {
			if text, ok := item.(string); ok {
				list = append(list, text)
			}
		}
		return list
	}
	return nil
}

// conflictingArgument refuses an apiserver argument that cannot stand beside
// join's: a second authentication configuration, or the OIDC flags, which the
// apiserver does not take together with one.
func conflictingArgument(file, argument string) error {
	argument = strings.TrimPrefix(argument, "--")
	flag, _, _ := strings.Cut(argument, "=")
	switch {
	case flag == "authentication-config" && argument != trustArgument:
		return fmt.Errorf("%s sets authentication-config to another file: merge the Platform's issuer by hand and use distribution existing", file)
	case strings.HasPrefix(flag, "oidc-"):
		return fmt.Errorf("%s sets %s, which the apiserver does not take beside authentication-config", file, flag)
	}
	return nil
}
