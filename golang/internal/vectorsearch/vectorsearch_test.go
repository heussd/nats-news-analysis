package vectorsearch

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig(t *testing.T) {
	config, err := Config("http://qdrant:7000")

	require.NoError(t, err)
	assert.Equal(t, "qdrant", config.Host)
	assert.Equal(t, 7000, config.Port)

	_, err = Config("qdrant:6334")
	assert.Error(t, err)
}
