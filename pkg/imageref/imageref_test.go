package imageref_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/imageref"
)

func TestOwnRegistryProject(t *testing.T) {
	cases := []struct {
		name, image, host, project string
		own                        bool
		err                        error
	}{
		{name: "own repository", image: "reg.example.com/proj-1/app:v1", host: "reg.example.com", project: "proj-1", own: true},
		{name: "nested repository", image: "reg.example.com/proj-1/a/b@sha256:" + sha, host: "reg.example.com", project: "proj-1", own: true},
		{name: "another registry", image: "docker.io/library/debian:stable", host: "reg.example.com"},
		{name: "short name is Docker Hub", image: "debian", host: "reg.example.com"},
		{name: "no own registry", image: "reg.example.com/proj-1/app", host: ""},
		{name: "no project part", image: "reg.example.com/app", host: "reg.example.com", own: true, err: imageref.ErrNoProject},
		{name: "not a reference", image: "Not A Ref", host: "reg.example.com", err: imageref.ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project, own, err := imageref.OwnRegistryProject(tc.image, tc.host)

			require.ErrorIs(t, err, tc.err)
			assert.Equal(t, tc.project, project)
			assert.Equal(t, tc.own, own)
		})
	}
}

const sha = "0000000000000000000000000000000000000000000000000000000000000000"
