package password

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestHasher(t *testing.T) {
	h, err := NewHasher(bcrypt.MinCost)
	require.NoError(t, err)

	first, err := h.Hash("a good password")
	require.NoError(t, err)
	second, err := h.Hash("a good password")
	require.NoError(t, err)

	assert.NotEqual(t, first, second, "salted")
	assert.True(t, h.Matches(first, "a good password"))
	assert.False(t, h.Matches(first, "another password"))

	for _, bad := range []string{"short", strings.Repeat("x", 73), strings.Repeat("é", 37)} {
		_, err := h.Hash(bad)
		assert.ErrorIs(t, err, ErrLength, "%d bytes", len(bad))
	}
}

func TestProductionCost(t *testing.T) {
	assert.GreaterOrEqual(t, Cost, 12)
}
