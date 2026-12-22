// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package grant

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/openndx/openndx/internal/pdp/decision"
)

// GrantStatus is the lifecycle state of an access grant.
type GrantStatus string

const (
	// GrantStatusActive grants the application access to the field until the
	// grant expires.
	GrantStatusActive GrantStatus = "active"
	// GrantStatusRevoked no longer grants access. The row is kept as a record.
	GrantStatusRevoked GrantStatus = "revoked"
)

// IsValid reports whether s is a known grant status.
func (s GrantStatus) IsValid() bool {
	switch s {
	case GrantStatusActive, GrantStatusRevoked:
		return true
	}
	return false
}

// The range a grant's length must fall in, in seconds: from one hour to 365
// days.
const (
	MinGrantDurationSeconds int64 = 60 * 60
	MaxGrantDurationSeconds int64 = 365 * 24 * 60 * 60
)

// grantExpiresAt returns when a grant of the given length starting at from
// expires. The length is checked before it is converted, so it can't overflow
// a time.Duration.
func grantExpiresAt(from time.Time, seconds int64) (time.Time, error) {
	if seconds < MinGrantDurationSeconds || seconds > MaxGrantDurationSeconds {
		return time.Time{}, fmt.Errorf("%w: grantDurationSeconds must be between %d and %d",
			ErrInvalidGrantRequest, MinGrantDurationSeconds, MaxGrantDurationSeconds)
	}
	return from.Add(time.Duration(seconds) * time.Second), nil
}

// AccessGrant represents the access_grants table: one application's access to
// one field. A field has at most one active plain grant and one active consent
// bypass grant per application.
//
// A consent bypass grant lets the application read a field that asks for the
// owner's consent without asking. It records the legal basis for doing so.
// Deciding who may create one is left to the caller, the Portal Backend.
type AccessGrant struct {
	ID            uuid.UUID   `gorm:"column:id;type:uuid;primaryKey;default:gen_random_uuid()"`
	SchemaID      string      `gorm:"column:schema_id;not null"`
	FieldName     string      `gorm:"column:field_name;not null"`
	ApplicationID string      `gorm:"column:application_id;not null"`
	ExpiresAt     time.Time   `gorm:"column:expires_at;not null"`
	Status        GrantStatus `gorm:"column:status;not null"`
	ConsentBypass bool        `gorm:"column:consent_bypass;not null"`
	LegalBasis    *string     `gorm:"column:legal_basis"`
	CreatedAt     time.Time   `gorm:"column:created_at;not null"`
	UpdatedAt     time.Time   `gorm:"column:updated_at;not null"`
}

// TableName specifies the table name for GORM
func (AccessGrant) TableName() string {
	return "access_grants"
}

// toFieldGrant converts AccessGrant to the grant a decision reads.
func (g *AccessGrant) toFieldGrant() decision.FieldGrant {
	return decision.FieldGrant{
		FieldKey: decision.FieldKey{SchemaID: g.SchemaID, FieldName: g.FieldName},
		Grant:    decision.Grant{ExpiresAt: g.ExpiresAt, ConsentBypass: g.ConsentBypass},
	}
}

// ToResponse converts AccessGrant to AccessGrantResponse
func (g *AccessGrant) ToResponse() AccessGrantResponse {
	return AccessGrantResponse{
		ID:            g.ID.String(),
		SchemaID:      g.SchemaID,
		FieldName:     g.FieldName,
		ApplicationID: g.ApplicationID,
		ExpiresAt:     g.ExpiresAt.UTC().Format(time.RFC3339),
		Status:        g.Status,
		ConsentBypass: g.ConsentBypass,
		LegalBasis:    g.LegalBasis,
		CreatedAt:     g.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:     g.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// field is the part of a field_policies row that granting reads: the field
// must exist, and a consent bypass grant needs a field that asks for consent.
// The field policy context owns the table; this model keeps grant independent
// of it.
type field struct {
	SchemaID        string `gorm:"column:schema_id"`
	FieldName       string `gorm:"column:field_name"`
	RequiresConsent bool   `gorm:"column:requires_consent"`
}

// TableName specifies the table name for GORM
func (field) TableName() string {
	return "field_policies"
}

// FieldKey names one field of one schema.
type FieldKey struct {
	SchemaID  string
	FieldName string
}
