package application_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/hostalloc"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/application"
)

func sha6(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:6]
}

func TestService_CreateApplication_WithNameStoresNameAndHostnameLabel(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.Name = "myapp"

	// Act
	app, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "myapp", app.Spec.Name)
	require.Equal(t, "myapp-"+sha6(app.Name), app.Labels[paasv1beta1.LabelHostname])
}

func TestService_CreateApplication_RejectsInvalidName(t *testing.T) {
	tests := map[string]string{
		"uppercase":       "MyApp",
		"leading digit":   "1app",
		"underscore":      "my_app",
		"leading hyphen":  "-app",
		"trailing hyphen": "app-",
		"dot":             "my.app",
		"too long":        strings.Repeat("a", 41),
	}
	for caseName, name := range tests {
		t.Run(caseName, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))
			in := createInput()
			in.Name = name

			// Act
			_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestService_CreateApplication_AcceptsNameOfMaxLength(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	in.Name = strings.Repeat("a", 40)

	// Act
	app, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.LessOrEqual(t, len(app.Labels[paasv1beta1.LabelHostname]), 63)
}

func TestService_CreateApplication_RejectsNameAlreadyUsedInTheEnvironment(t *testing.T) {
	// Arrange
	existing := existingApplication("app-existing", "old")
	existing.Spec.Name = "myapp"
	c := newClient(t, readyEnvironment(testProject), existing)
	in := createInput()
	in.Name = "myapp"

	// Act
	_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, application.ErrNameTaken)
}

func TestService_CreateApplication_AllowsSameNameInAnotherEnvironment(t *testing.T) {
	// Arrange
	other := existingApplication("app-existing", "old")
	other.Namespace = "env-other"
	other.Spec.Name = "myapp"
	c := newClient(t, readyEnvironment(testProject), other)
	in := createInput()
	in.Name = "myapp"

	// Act
	_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
}

func TestService_CreateApplication_RecomputesHostnameWhenAnotherApplicationHoldsIt(t *testing.T) {
	// Arrange: an Application in another Environment already holds the
	// attempt-0 hostname this ID would get.
	id := workloadid.New(workloadid.Application)
	taken := hostalloc.Label("myapp", id, 0)
	holder := existingApplication("app-holder", "holder")
	holder.Namespace = "env-other"
	holder.Labels = map[string]string{paasv1beta1.LabelHostname: taken}
	c := newClient(t, readyEnvironment(testProject), holder)
	s := application.NewService(c, newDirectory(), application.WithIDGenerator(func() string { return id }))
	in := createInput()
	in.Name = "myapp"

	// Act
	app, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, id, app.Name)
	require.Equal(t, hostalloc.Label("myapp", id, 1), app.Labels[paasv1beta1.LabelHostname])
	require.NotEqual(t, taken, app.Labels[paasv1beta1.LabelHostname])
}
