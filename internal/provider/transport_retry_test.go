package provider

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countRoundTripper always answers 429 and counts wire requests so retry
// behavior can be verified fully offline.
type countRoundTripper struct {
	calls atomic.Int64
}

func (rt *countRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	return &http.Response{
		StatusCode: 429,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":"simulated"}`)),
	}, nil
}

func newRetryTestTransport(rt http.RoundTripper) *Transport {
	tr := NewTransport(NewMemoryVault(true))
	tr.BaseDelay = time.Millisecond
	tr.HTTPClient = &http.Client{Transport: rt, Timeout: 5 * time.Second}
	return tr
}

func retryTestSpec() RequestSpec {
	return RequestSpec{
		Provider: ProviderOpenAI, Operation: "chat.completions",
		Model: "fixture-model", Endpoint: "http://localhost:11434/v1",
		Payload: map[string]any{"messages": []map[string]any{{"role": "user", "content": "hi"}}},
	}
}

// Flows that do not opt in must keep the production default retry behavior.
func TestExecuteJSONDefaultRetriesUnchangedWithoutOverride(t *testing.T) {
	rt := &countRoundTripper{}
	tr := newRetryTestTransport(rt) // MaxRetries = 2 (production default)
	if _, err := tr.ExecuteJSON(context.Background(), retryTestSpec()); err == nil {
		t.Fatal("expected 429 error")
	}
	if got := rt.calls.Load(); got != 3 {
		t.Fatalf("wire calls = %d, want MaxRetries+1 = 3 without override", got)
	}
}

// A flow with its own retry loop caps the transport so attempts are not
// multiplied across layers.
func TestExecuteJSONWithMaxRetriesOverrideCapsWireAttempts(t *testing.T) {
	rt := &countRoundTripper{}
	tr := newRetryTestTransport(rt)
	ctx := WithMaxRetries(context.Background(), 0)
	if _, err := tr.ExecuteJSON(ctx, retryTestSpec()); err == nil {
		t.Fatal("expected 429 error")
	}
	if got := rt.calls.Load(); got != 1 {
		t.Fatalf("wire calls = %d, want 1 with override 0", got)
	}
}
