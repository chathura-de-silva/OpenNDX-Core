// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package federator

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"github.com/openndx/openndx/internal/oe/internals/errors"
	"github.com/openndx/openndx/internal/oe/pkg/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const personSchemaSDL = `
	directive @sourceInfo(providerField: String!, schemaId: String!) on FIELD_DEFINITION
	type Query {
		personInfo(nic: String!): PersonInfo @sourceInfo(providerField: "person", schemaId: "identity-registry-schema")
	}
	type PersonInfo {
		fullName: String @sourceInfo(providerField: "person.fullName", schemaId: "identity-registry-schema")
	}
`

var personArgMappings = []*graphql.ArgMapping{
	{SchemaID: "identity-registry-schema", Source: "Query.personInfo(nic:)", Target: "person(nic:)"},
}

// federate prepares request and executes the plan, as query.Service does once
// access is allowed.
func federate(ctx context.Context, f *Federator, request graphql.Request) graphql.Response {
	plan, rejected := f.Prepare(ctx, request)
	if rejected != nil {
		return *rejected
	}
	return f.Execute(ctx, "app-123", plan)
}

// TestNew tests that New fails fast on configuration that would reject every request.
func TestNew(t *testing.T) {
	providers := fakeRegistry{}
	compiled := compileSchema(t, "type Query { a: String }", nil)

	t.Run("fails without a provider registry", func(t *testing.T) {
		_, err := New(nil, compiled, nil)
		assert.EqualError(t, err, "fatal configuration error: a provider registry is required")
	})

	t.Run("fails without a consumer schema", func(t *testing.T) {
		_, err := New(providers, nil, nil)
		assert.EqualError(t, err, "fatal configuration error: a consumer schema is required")
	})

	t.Run("records nothing without an auditor", func(t *testing.T) {
		f, err := New(providers, compiled, nil)
		require.NoError(t, err)
		assert.Equal(t, noopAuditor{}, f.auditor)
	})
}

// fakeProvider is an in-memory ProviderClient that records the request it receives.
type fakeProvider struct {
	resp graphql.Response
	err  error

	mu  sync.Mutex
	got []graphql.Request
}

func (p *fakeProvider) Execute(_ context.Context, req graphql.Request) (graphql.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, req)
	return p.resp, p.err
}

// fakeRegistry is a ProviderRegistry keyed by schema ID.
type fakeRegistry map[string]*fakeProvider

func (r fakeRegistry) Get(schemaID string) (ProviderClient, bool) {
	p, ok := r[schemaID]
	if !ok {
		return nil, false
	}
	return p, true
}

// recordingAuditor is an Auditor that records provider fetches.
type recordingAuditor struct {
	mu      sync.Mutex
	fetches []ProviderFetch
	errs    []error
}

func (a *recordingAuditor) ProviderFetch(_ context.Context, fetch ProviderFetch, _ *graphql.Response, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.fetches = append(a.fetches, fetch)
	a.errs = append(a.errs, err)
}

func TestPrepare(t *testing.T) {
	req := graphql.Request{Query: `query { personInfo(nic: "123") { fullName } }`}

	t.Run("plans the provider fields the query reads and keeps its operation", func(t *testing.T) {
		f, err := New(fakeRegistry{}, compileSchema(t, personSchemaSDL, personArgMappings), nil)
		require.NoError(t, err)

		plan, rejected := f.Prepare(context.Background(), req)

		require.Nil(t, rejected)
		assert.Equal(t, []ProviderField{{SchemaID: "identity-registry-schema", FieldName: "person.fullName"}}, plan.RequiredFields())
		ownerID, err := plan.Operation().DataOwnerID("nic")
		require.NoError(t, err)
		assert.Equal(t, "123", ownerID, "the operation holds the query's arguments")
	})
}

func TestPrepare_ValidatesAgainstSchema(t *testing.T) {
	schemaSDL := `
		type Query {
			personInfo(nic: String!): PersonInfo
		}
		type PersonInfo {
			fullName: String @sourceInfo(providerField: "person.fullName", schemaId: "identity-registry-schema")
		}
	`

	tests := []struct {
		name    string
		query   string
		message string
	}{
		{"unknown field", `query { personInfo(nic: "123") { age } }`, `Cannot query field "age" on type "PersonInfo".`},
		{"wrong argument type", `query { personInfo(nic: 123) { fullName } }`, `String cannot represent a non string value: 123`},
		{"missing required argument", `query { personInfo { fullName } }`, `Field "personInfo" argument "nic" of type "String!" is required, but it was not provided.`},
		{"syntax error", `query { personInfo(nic: "123" { fullName } }`, `Expected Name, found {`},
	}
	for _, tt := range tests {
		t.Run("rejects a query with a "+tt.name, func(t *testing.T) {
			f, err := New(fakeRegistry{}, compileSchema(t, schemaSDL, personArgMappings), nil)
			require.NoError(t, err)

			plan, rejected := f.Prepare(context.Background(), graphql.Request{Query: tt.query})

			assert.Nil(t, plan, "an invalid query must not be planned")
			require.NotNil(t, rejected)
			require.Len(t, rejected.Errors, 1)
			reported := rejected.Errors[0].(map[string]interface{})
			assert.Equal(t, tt.message, reported["message"])
			assert.Equal(t, map[string]interface{}{"code": errors.CodeBadRequest}, reported["extensions"])
			assert.NotEmpty(t, reported["locations"])
		})
	}
}

func TestExecute(t *testing.T) {
	req := graphql.Request{Query: `query { personInfo(nic: "123") { fullName } }`}

	t.Run("sends sub-queries through the provider client and audits them", func(t *testing.T) {
		identityRegistry := &fakeProvider{resp: graphql.Response{Data: map[string]interface{}{
			"person": map[string]interface{}{"fullName": "Jane Doe"},
		}}}
		auditor := &recordingAuditor{}
		f, err := New(
			fakeRegistry{"identity-registry-schema": identityRegistry},
			compileSchema(t, personSchemaSDL, personArgMappings),
			auditor,
		)
		require.NoError(t, err)

		resp := federate(context.Background(), f, req)

		require.Empty(t, resp.Errors)
		assert.Equal(t, map[string]interface{}{"fullName": "Jane Doe"}, resp.Data["personInfo"])
		require.Len(t, identityRegistry.got, 1)
		assert.Contains(t, identityRegistry.got[0].Query, `person(nic: $nic)`)
		assert.Equal(t, map[string]interface{}{"nic": "123"}, identityRegistry.got[0].Variables)
		require.Len(t, auditor.fetches, 1)
		assert.Equal(t, ProviderFetch{
			ApplicationID:   "app-123",
			SchemaID:        "identity-registry-schema",
			Query:           identityRegistry.got[0].Query,
			RequestedFields: []string{"person.fullName"},
		}, auditor.fetches[0])
		assert.NoError(t, auditor.errs[0])
	})

	t.Run("audits a failed provider fetch and reports its fields as null", func(t *testing.T) {
		auditor := &recordingAuditor{}
		f, err := New(
			fakeRegistry{"identity-registry-schema": &fakeProvider{err: fmt.Errorf("connection refused")}},
			compileSchema(t, personSchemaSDL, personArgMappings),
			auditor,
		)
		require.NoError(t, err)

		resp := federate(context.Background(), f, req)

		assert.Equal(t, map[string]interface{}{"fullName": nil}, resp.Data["personInfo"])
		assert.Equal(t, []interface{}{map[string]interface{}{
			"message":    "Failed to fetch data from provider for schema identity-registry-schema",
			"path":       []any{"personInfo", "fullName"},
			"extensions": map[string]interface{}{"code": errors.CodeProviderError},
		}}, resp.Errors)
		require.Len(t, auditor.errs, 1)
		assert.EqualError(t, auditor.errs[0], "connection refused")
	})

	t.Run("reports the fields of a schema with no provider as null beside a fetched one", func(t *testing.T) {
		// The fetch with a provider comes first, so its goroutine runs while the
		// loop records the fetch without one; run with -race.
		identityRegistry := &fakeProvider{resp: graphql.Response{Data: map[string]interface{}{
			"person": map[string]interface{}{"fullName": "Jane Doe"},
		}}}
		auditor := &recordingAuditor{}
		f, err := New(
			fakeRegistry{"identity-registry-schema": identityRegistry},
			compileSchema(t, `
				type Query {
					personInfo(nic: String!): PersonInfo
				}
				type PersonInfo {
					fullName: String @sourceInfo(providerField: "person.fullName", schemaId: "identity-registry-schema")
					birthDate: String @sourceInfo(providerField: "civilRecord.birthDate", schemaId: "civil-registry-schema")
				}
			`, personArgMappings),
			auditor,
		)
		require.NoError(t, err)

		resp := federate(context.Background(), f, graphql.Request{Query: `query { personInfo(nic: "123") { fullName birthDate } }`})

		assert.Equal(t, map[string]interface{}{"fullName": "Jane Doe", "birthDate": nil}, resp.Data["personInfo"])
		assert.Equal(t, []interface{}{map[string]interface{}{
			"message":    "Failed to fetch data from provider for schema civil-registry-schema",
			"path":       []any{"personInfo", "birthDate"},
			"extensions": map[string]interface{}{"code": errors.CodeProviderError},
		}}, resp.Errors)
		require.Len(t, auditor.fetches, 1, "only a fetch sent to a provider is audited")
		assert.Equal(t, "identity-registry-schema", auditor.fetches[0].SchemaID)
	})

	t.Run("rejects a plan without fetches", func(t *testing.T) {
		identityRegistry := &fakeProvider{}
		f, err := New(fakeRegistry{"identity-registry-schema": identityRegistry}, compileSchema(t, personSchemaSDL, personArgMappings), nil)
		require.NoError(t, err)
		plan, rejected := f.Prepare(context.Background(), graphql.Request{Query: `query { personInfo(nic: "123") { __typename } }`})
		require.Nil(t, rejected)

		resp := f.Execute(context.Background(), "app-123", plan)

		assert.Nil(t, resp.Data)
		assert.Equal(t, []interface{}{map[string]interface{}{"message": "No valid service queries found in the request"}}, resp.Errors)
		assert.Empty(t, identityRegistry.got)
	})
}

// TestPrepare_KeepsQueryValuesOutOfTheLog sends queries whose error
// messages quote a value from the query, such as a data owner's ID.
func TestPrepare_KeepsQueryValuesOutOfTheLog(t *testing.T) {
	schemaSDL := `
		type Query {
			personInfo(nic: ID!): PersonInfo
		}
		type PersonInfo {
			fullName: String @sourceInfo(providerField: "person.fullName", schemaId: "identity-registry-schema")
		}
	`
	// A whole number beyond 2^53-1, which a variable of type ID can't hold exactly.
	const unsafeID = 98765432109876543210.0

	tests := []struct {
		name    string
		request graphql.Request
		value   string   // the value the error message quotes
		logged  []string // what the log says instead
	}{
		{
			name:    "a syntax error",
			request: graphql.Request{Query: `query { personInfo(nic: "x") { fullName } } 4217`},
			value:   "4217",
			logged:  []string{"Failed to parse query"},
		},
		{
			name:    "an argument of the wrong type",
			request: graphql.Request{Query: `query { personInfo(nic: 4217.5) { fullName } }`},
			value:   "4217.5",
			logged:  []string{"Query failed validation against the schema", "ValuesOfCorrectType"},
		},
		{
			name: "a variable of the wrong type",
			request: graphql.Request{
				Query:     `query ($nic: ID!) { personInfo(nic: $nic) { fullName } }`,
				Variables: map[string]any{"nic": unsafeID},
			},
			value:  fmt.Sprintf("%g", unsafeID),
			logged: []string{"Failed to normalize query"},
		},
	}
	for _, tt := range tests {
		t.Run("keeps the value in "+tt.name+" out of the log", func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })

			f, err := New(fakeRegistry{"identity-registry-schema": &fakeProvider{}}, compileSchema(t, schemaSDL, nil), nil)
			require.NoError(t, err)

			plan, rejected := f.Prepare(context.Background(), tt.request)

			assert.Nil(t, plan)
			require.NotNil(t, rejected)
			require.Len(t, rejected.Errors, 1)
			reported := rejected.Errors[0].(map[string]interface{})
			assert.Contains(t, reported["message"], tt.value, "the consumer sees the value it sent")
			for _, logged := range tt.logged {
				assert.Contains(t, logs.String(), logged)
			}
			assert.NotContains(t, logs.String(), tt.value)
		})
	}
}

// TestFederate_SharedSchemaConcurrently runs queries in parallel against one
// compiled schema; run with -race to check the schema is only read.
func TestFederate_SharedSchemaConcurrently(t *testing.T) {
	compiled := compileSchema(t, `
		type Query {
			personInfo(nic: String!): PersonInfo
		}
		type PersonInfo {
			fullName: String @sourceInfo(providerField: "person.fullName", schemaId: "identity-registry-schema")
			address: String @sourceInfo(providerField: "person.address", schemaId: "identity-registry-schema")
		}
	`, personArgMappings)
	identityRegistry := &fakeProvider{resp: graphql.Response{Data: map[string]interface{}{
		"person": map[string]interface{}{"fullName": "Jane Doe", "address": "Central City"},
	}}}
	f, err := New(fakeRegistry{"identity-registry-schema": identityRegistry}, compiled, nil)
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := federate(context.Background(), f, graphql.Request{Query: `query { personInfo(nic: "123") { fullName address } }`})
			assert.Empty(t, resp.Errors)
			assert.Equal(t, map[string]interface{}{"fullName": "Jane Doe", "address": "Central City"}, resp.Data["personInfo"])
		}()
	}
	wg.Wait()
}

func TestProviderLookup(t *testing.T) {
	p := &fakeProvider{}
	registry := ProviderLookup(func(schemaID string) (*fakeProvider, bool) {
		if schemaID == "identity-registry-schema" {
			return p, true
		}
		return nil, false
	})

	got, ok := registry.Get("identity-registry-schema")
	require.True(t, ok)
	assert.Same(t, p, got)

	got, ok = registry.Get("unknown")
	assert.False(t, ok)
	assert.Nil(t, got, "a missing provider must be an untyped nil ProviderClient")
}
