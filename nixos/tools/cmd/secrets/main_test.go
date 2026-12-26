package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSameYAML(t *testing.T) {
	require.True(t, sameYAML("net:\n  ppp-login: user\n", "net:\n    ppp-login: user\n"), "indentation differences are the same data")
	require.True(t, sameYAML("login: \"user\"\n", "login: user\n"), "quoting differences are the same data")
	require.True(t, sameYAML("a: 1\nb: 2\n", "b: 2\na: 1\n"), "key order is irrelevant")
	require.True(t, sameYAML("login: user\n", "login: user"), "trailing newline is irrelevant")

	require.False(t, sameYAML("login: user\n", "login: other\n"), "changed value must trigger re-encryption")
	require.False(t, sameYAML("login: user\n", "login: user\nextra: 1\n"), "new key must trigger re-encryption")
	require.False(t, sameYAML("login: 1\n", "login: \"1\"\n"), "number vs string are different data")
	require.False(t, sameYAML("a: [break\n", "a: [break\n"), "invalid yaml never matches")
	require.False(t, sameYAML("", "a: 1\n"), "empty document is not equal to data")
}
