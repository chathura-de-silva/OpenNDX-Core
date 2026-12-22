// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2026 Lanka Software Foundation

package federator

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/openndx/openndx/internal/oe/pkg/graphql"
)

// fetchResult is the outcome of one fetch: the provider's response, or the error
// that stopped it.
type fetchResult struct {
	response graphql.Response
	err      error
}

// Execute runs the fetches of plan, which Prepare made, and merges their results
// into the consumer response. The provider calls are audited as made for appID.
// A plan without fetches is rejected.
func (f *Federator) Execute(ctx context.Context, appID string, plan *Plan) graphql.Response {
	if len(plan.fetches) == 0 {
		slog.InfoContext(ctx, "No valid service queries found in the request")
		return createErrorResponse("No valid service queries found in the request", nil)
	}
	results := f.fetchAll(ctx, appID, plan.fetches)
	return merge(plan.op, plan, results)
}

// fetchAll runs fetches concurrently and returns their results when all have
// finished. Each provider call is audited.
func (f *Federator) fetchAll(ctx context.Context, appID string, fetches []*fetch) map[*fetch]fetchResult {
	// Each fetch writes only its own slot, so the goroutines share nothing; the
	// map is built once they have all finished.
	slots := make([]fetchResult, len(fetches))
	var wg sync.WaitGroup

	for i, ft := range fetches {
		client, ok := f.providers.Get(ft.schemaID)
		if !ok {
			slog.InfoContext(ctx, "Provider not found", "Schema ID", ft.schemaID)
			slots[i] = fetchResult{err: fmt.Errorf("no provider is configured for schema %s", ft.schemaID)}
			continue
		}

		wg.Add(1)
		go func(i int, ft *fetch, client ProviderClient) {
			defer wg.Done()

			audit := ProviderFetch{
				ApplicationID:   appID,
				SchemaID:        ft.schemaID,
				Query:           ft.query,
				RequestedFields: ft.fields,
			}
			response, err := client.Execute(ctx, graphql.Request{Query: ft.query, Variables: ft.variables})
			if err != nil {
				slog.InfoContext(ctx, "Request failed to the Provider", "Schema ID", ft.schemaID, "Error", err)
				f.auditor.ProviderFetch(ctx, audit, nil, err)
			} else {
				f.auditor.ProviderFetch(ctx, audit, &response, nil)
			}

			slots[i] = fetchResult{response: response, err: err}
		}(i, ft, client)
	}

	wg.Wait()
	results := make(map[*fetch]fetchResult, len(fetches))
	for i, ft := range fetches {
		results[ft] = slots[i]
	}
	return results
}
