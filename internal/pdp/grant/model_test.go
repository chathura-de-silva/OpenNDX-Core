// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package grant

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAccessGrant_ToResponse(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	g := AccessGrant{
		ID:            uuid.New(),
		SchemaID:      "schema-123",
		FieldName:     "person.fullName",
		ApplicationID: "client-1",
		ExpiresAt:     time.Date(2026, 2, 1, 5, 30, 0, 0, ist),
		Status:        GrantStatusActive,
		CreatedAt:     time.Date(2026, 1, 1, 5, 30, 0, 0, ist),
		UpdatedAt:     time.Date(2026, 1, 2, 5, 30, 0, 0, ist),
	}

	assert.Equal(t, "access_grants", g.TableName())
	assert.Equal(t, AccessGrantResponse{
		ID:            g.ID.String(),
		SchemaID:      "schema-123",
		FieldName:     "person.fullName",
		ApplicationID: "client-1",
		ExpiresAt:     "2026-02-01T00:00:00Z",
		Status:        GrantStatusActive,
		CreatedAt:     "2026-01-01T00:00:00Z",
		UpdatedAt:     "2026-01-02T00:00:00Z",
	}, g.ToResponse())
}

func TestAccessGrant_ToResponse_ConsentBypass(t *testing.T) {
	legalBasis := "Police Act s.12"
	g := AccessGrant{
		ID:            uuid.New(),
		Status:        GrantStatusActive,
		ConsentBypass: true,
		LegalBasis:    &legalBasis,
	}

	response := g.ToResponse()
	assert.True(t, response.ConsentBypass)
	assert.Equal(t, &legalBasis, response.LegalBasis)
}

func TestGrantExpiresAt(t *testing.T) {
	// 31 January: a calendar month would end on 3 March, 30 days end on 2 March.
	from := time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)

	valid := map[string]struct {
		seconds int64
		want    time.Time
	}{
		"minimum":     {3600, time.Date(2026, 1, 31, 13, 0, 0, 0, time.UTC)},
		"thirty days": {2592000, time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)},
		"maximum":     {31536000, time.Date(2027, 1, 31, 12, 0, 0, 0, time.UTC)},
	}
	for name, tc := range valid {
		t.Run(name, func(t *testing.T) {
			got, err := grantExpiresAt(from, tc.seconds)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	for name, seconds := range map[string]int64{
		"zero":          0,
		"negative":      -3600,
		"below minimum": 3599,
		"above maximum": 31536001,
		"overflow":      1 << 62,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := grantExpiresAt(from, seconds)
			assert.ErrorIs(t, err, ErrInvalidGrantRequest)
			assert.EqualError(t, err,
				"invalid access grant request: grantDurationSeconds must be between 3600 and 31536000")
		})
	}
}

func TestGrantStatus_IsValid(t *testing.T) {
	assert.True(t, GrantStatusActive.IsValid())
	assert.True(t, GrantStatusRevoked.IsValid())
	assert.False(t, GrantStatus("pending").IsValid())
	assert.False(t, GrantStatus("").IsValid())
}
