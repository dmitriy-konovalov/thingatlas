package main

import (
	"mime"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRegisterMimesServesWebAppManifest(t *testing.T) {
	registerMimes()

	assert.Equal(t, "application/manifest+json", mime.TypeByExtension(".webmanifest"))
}
