package manifestcmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const emptySecretManifest = `apiVersion: minerva.dev/v1
kind: Secret
metadata: {name: api-token, project: shop}
---
apiVersion: minerva.dev/v1
kind: Config
metadata: {name: web, project: shop, environment: prod}
spec:
  secretRefs:
    - {name: TOKEN, secret: api-token, version: 1}
`

func TestPlan_SaysHowToGiveAnEmptySecretItsValue(t *testing.T) {
	out, _, err := run(t, &fakeBackend{}, "", "plan", "-f", writeManifest(t, emptySecretManifest))

	require.NoError(t, err)
	assert.Contains(t, out, "minerva secrets versions add api-token --project p1 --data-file -")
}
