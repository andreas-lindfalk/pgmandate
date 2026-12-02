package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// demo -large defines actions with receivers on this machine, so it seeds
// only a database on this machine unless told otherwise.
func TestTheLargeDemoSeedsOnlyALocalDatabase(t *testing.T) {
	for raw, local := range map[string]bool{
		"postgres://u:p@127.0.0.1:5432/mandate":        true,
		"postgres://u:p@localhost/mandate":             true,
		"postgres://u:p@[::1]:5432/mandate":            true,
		"postgres:///mandate?host=/var/run/postgresql": true,
		"postgres://u:p@db.example.com:5432/mandate":   false,
		"postgres://u:p@10.0.0.5:5432/mandate":         false,
		"::not a url":                                  false,
	} {
		require.Equal(t, local, localDatabase(raw), raw)
	}
}
