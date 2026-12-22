// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package models

import "errors"

// ConsentStatus represents the status of a consent record
type ConsentStatus string

// ConsentStatus constants
const (
	StatusPending  ConsentStatus = "pending"
	StatusApproved ConsentStatus = "approved"
	StatusRejected ConsentStatus = "rejected"
	StatusExpired  ConsentStatus = "expired"
	StatusRevoked  ConsentStatus = "revoked"
)

// ConsentType represents the type of consent mechanism
type ConsentType string

// ConsentType constants
const (
	TypeRealtime ConsentType = "realtime"
	TypeOffline  ConsentType = "offline"
)

// ConsentPortalAction represents the action taken in the consent portal
type ConsentPortalAction string

// ConsentPortalAction constants
const (
	ActionApprove ConsentPortalAction = "approve"
	ActionReject  ConsentPortalAction = "reject"
	ActionRevoke  ConsentPortalAction = "revoke"
)

// How long an approved consent grants access, in seconds: a request may ask
// for one minute to 30 days, and gets one hour when it doesn't ask.
const (
	MinGrantDurationSeconds     int64 = 60
	MaxGrantDurationSeconds     int64 = 30 * 24 * 60 * 60
	DefaultGrantDurationSeconds int64 = 60 * 60
)

// OwnerType represents the owner enum (matches PolicyDecisionPoint Owner type)
type OwnerType string

const (
	OwnerCitizen OwnerType = "citizen"
)

// Sentinel errors for consent operations
// These errors can be checked using errors.Is()
var (
	ErrConsentNotFound     = errors.New("consent record not found")
	ErrConsentCreateFailed = errors.New("failed to create consent record")
	ErrConsentUpdateFailed = errors.New("failed to update consent record")
	ErrConsentGetFailed    = errors.New("failed to get consent records")
	ErrPortalRequestFailed = errors.New("failed to process consent portal request")
	ErrConsentNotPending   = errors.New("consent is not pending")
	ErrConsentNotRevocable = errors.New("consent is not approved and cannot be revoked")
	ErrConsentAccessDenied = errors.New("consent belongs to a different owner")
)

// ConsentErrorCode represents an error code
type ConsentErrorCode string

// ConsentErrorCode constants
const (
	ErrorCodeConsentNotFound     ConsentErrorCode = "CONSENT_NOT_FOUND"
	ErrorCodeInternalError       ConsentErrorCode = "INTERNAL_ERROR"
	ErrorCodeBadRequest          ConsentErrorCode = "BAD_REQUEST"
	ErrorCodeUnauthorized        ConsentErrorCode = "UNAUTHORIZED"
	ErrorCodeForbidden           ConsentErrorCode = "FORBIDDEN"
	ErrorCodeMethodNotAllowed    ConsentErrorCode = "METHOD_NOT_ALLOWED"
	ErrorCodeConsentNotPending   ConsentErrorCode = "CONSENT_NOT_PENDING"
	ErrorCodeConsentNotRevocable ConsentErrorCode = "CONSENT_NOT_REVOCABLE"
)

// Pagination bounds for listing an owner's consents in the portal
const (
	DefaultConsentListLimit = 20
	MaxConsentListLimit     = 100
)

// UpdateByMessage represents who updated the consent with specific message
type UpdateByMessage string

// UpdateByMessage constants
const (
	RevokedByNewConsentWithDifferentFields UpdateByMessage = "System: revoked due to new consent with different fields"
)
