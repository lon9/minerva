package main

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A client left out of the finder panics only when a design declares that kind.
func TestGatewayBackendsFinderHasEveryClient(t *testing.T) {
	_, finder, done, err := gatewayBackends{host: "localhost:1"}.ForToken(context.Background(), "token")
	require.NoError(t, err)
	defer done()

	v := reflect.ValueOf(finder)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if name == "IAM" {
			// The AI design check declares no IAM kind, and is given no way
			// to read grants.
			assert.True(t, v.Field(i).IsNil())
			continue
		}
		assert.False(t, v.Field(i).IsNil(), "ClientFinder.%s is not wired", name)
	}
}
