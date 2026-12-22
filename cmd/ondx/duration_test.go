// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseGrantDuration(t *testing.T) {
	valid := map[string]int64{
		"30d":   2592000,
		"90d":   7776000,
		"1y":    31536000,
		"720h":  2592000,
		"1h30m": 5400,
		"3600s": 3600,
	}
	for input, want := range valid {
		t.Run(input, func(t *testing.T) {
			got, err := parseGrantDuration(input)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}

	for _, input := range []string{
		"", "abc", "d", "30", "1.5d", "0d", "-1d", "0s", "-1h", "500ms", "1500ms", "99999999999999y",
		"-281474976710655d", "-292471208677y",
	} {
		t.Run("invalid "+input, func(t *testing.T) {
			_, err := parseGrantDuration(input)
			assert.Error(t, err)
		})
	}
}
