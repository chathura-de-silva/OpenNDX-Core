// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Units --grant-duration takes on top of Go's durations. A year is 365 days,
// as in the PDP's limit.
const (
	day  = 24 * time.Hour
	year = 365 * day
)

// parseGrantDuration reads a grant length the way people write it: <n>d for
// days, <n>y for years, or a Go duration such as 720h. The APIs take whole
// seconds, so that is what it returns; the PDP checks the range.
func parseGrantDuration(s string) (int64, error) {
	invalid := fmt.Errorf("invalid grant duration %q: expected days (30d), years (1y) or a Go duration (720h)", s)

	var unit time.Duration
	switch {
	case strings.HasSuffix(s, "d"):
		unit = day
	case strings.HasSuffix(s, "y"):
		unit = year
	}

	var d time.Duration
	if unit != 0 {
		n, err := strconv.ParseInt(s[:len(s)-1], 10, 64)
		// Bound n on both sides: a large negative count would otherwise
		// wrap around to a positive duration.
		if err != nil || n <= 0 || n > math.MaxInt64/int64(unit) {
			return 0, invalid
		}
		d = time.Duration(n) * unit
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return 0, invalid
		}
	}

	if d <= 0 || d%time.Second != 0 {
		return 0, fmt.Errorf("invalid grant duration %q: must be a positive whole number of seconds", s)
	}
	return int64(d / time.Second), nil
}
