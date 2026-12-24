package config

import (
	"testing"
	"time"

	"github.com/ardanlabs/conf/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_WebConf_Defaults(t *testing.T) {
	var cfg Config
	_, err := conf.Parse("HBOXTEST", &cfg)
	require.NoError(t, err)

	assert.Equal(t, int64(10), cfg.Web.MaxUploadSize)
	assert.Equal(t, int64(2048), cfg.Web.MaxImportSize)
	assert.Equal(t, int64(64), cfg.Web.MaxParseMemory)
	assert.Equal(t, 10*time.Second, cfg.Web.ReadTimeout)
	assert.Equal(t, 10*time.Second, cfg.Web.WriteTimeout)
	assert.Equal(t, 30*time.Second, cfg.Web.IdleTimeout)
}
