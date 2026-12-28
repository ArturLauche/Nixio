package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wiothemilo-lang/Nixio/internal/provider"
)

// captureRoundTripper records every wire request body and replays scripted
// responses, so tests can count billed attempts and compare prompts fully
// offline. It refuses any host except the loopback fixture endpoint.
type captureRoundTripper struct {
	mu      sync.Mutex
	bodies  [][]byte
	handler func(call int) (status int, reply string)
}

func (rt *captureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "localhost:11434" {
		return nil, fmt.Errorf("TRANSLATE_TEST_NETWORK_BLOCKED: %s", req.URL.String())
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	rt.mu.Lock()
	rt.bodies = append(rt.bodies, body)
	call := len(rt.bodies)
	rt.mu.Unlock()
	status, reply := rt.handler(call)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(reply)),
	}, nil
}

func (rt *captureRoundTripper) wireCalls() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.bodies)
}

// userPrompts decodes each recorded OpenAI chat request and returns the user
// message content, i.e. the exact prompt billed on the wire.
func (rt *captureRoundTripper) userPrompts(t *testing.T) []string {
	t.Helper()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	var out []string
	for _, b := range rt.bodies {
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(b, &payload); err != nil {
			t.Fatalf("recorded request body is not valid JSON: %v", err)
		}
		for _, m := range payload.Messages {
			if m.Role == "user" {
				out = append(out, m.Content)
			}
		}
	}
	return out
}

func newTranslateTestTransport(rt http.RoundTripper) *provider.Transport {
	// NewTransport keeps the production default MaxRetries=2 on purpose: the
	// cap tests must prove the context override defeats that default.
	tr := provider.NewTransport(provider.NewMemoryVault(true))
	tr.BaseDelay = time.Millisecond
	tr.HTTPClient = &http.Client{Transport: rt, Timeout: 5 * time.Second}
	return tr
}

func openAITextReply(t *testing.T, text string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"choices": []map[string]any{{
			"finish_reason": "stop",
			"message":       map[string]any{"role": "assistant", "content": text},
		}},
		"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
	})
	if err != nil {
		t.Fatalf("marshal reply: %v", err)
	}
	return string(raw)
}

var translateTestBoxes = []TranslateBoxInput{
	{ID: "b1", Text: "Hello"},
	{ID: "b2", Text: "World"},
}

const translateTestEndpoint = "http://localhost:11434/v1"

func runTranslateForTest(tr *provider.Transport, ledger *provider.TokenLedger) (map[string]string, int, error) {
	return RunTranslateBoxes(context.Background(), tr, provider.ProviderOpenAI, "fixture-model", translateTestEndpoint, "", "", translateTestBoxes, ledger)
}

// A content/parse failure must make the next billed attempt carry error
// feedback instead of resending the identical prompt.
func TestRunTranslateBoxesParseErrorRetrySendsFeedbackPrompt(t *testing.T) {
	valid := `{"lines":[{"id":"b1","text":"Xin chào"},{"id":"b2","text":"Thế giới"}]}`
	rt := &captureRoundTripper{handler: func(call int) (int, string) {
		if call == 1 {
			// Malformed reply: no JSON object at all.
			return http.StatusOK, openAITextReply(t, "this is not json")
		}
		return http.StatusOK, openAITextReply(t, valid)
	}}
	tr := newTranslateTestTransport(rt)
	ledger := provider.NewTokenLedger(0, 0)

	got, attempts, err := runTranslateForTest(tr, ledger)
	if err != nil {
		t.Fatalf("expected recovery on retry, got error: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
	if rt.wireCalls() != 2 {
		t.Fatalf("wire calls = %d, want 2", rt.wireCalls())
	}
	if got["b1"] != "Xin chào" || got["b2"] != "Thế giới" || len(got) != 2 {
		t.Fatalf("translations mismatch: %v", got)
	}
	prompts := rt.userPrompts(t)
	if len(prompts) != 2 {
		t.Fatalf("prompts = %d, want 2", len(prompts))
	}
	if prompts[0] == prompts[1] {
		t.Fatal("retry resent the identical prompt; expected error feedback to differ")
	}
	if strings.Contains(prompts[0], "[Retry") {
		t.Fatalf("first attempt must not carry feedback, got: %q", prompts[0])
	}
	if !strings.Contains(prompts[1], "[Retry 2/3]") {
		t.Fatalf("retry prompt missing attempt counter: %q", prompts[1])
	}
	if !strings.Contains(prompts[1], "INVALID_JSON_OBJECT") {
		t.Fatalf("retry prompt missing the parse error feedback: %q", prompts[1])
	}
	if !strings.HasPrefix(prompts[1], prompts[0]) {
		t.Fatal("retry prompt must keep the original instruction and only append feedback")
	}
	p, o, calls, _ := ledger.Totals()
	if calls != 2 || p != 20 || o != 10 {
		t.Fatalf("ledger totals = (%d prompt, %d output, %d calls), want (20, 10, 2)", p, o, calls)
	}
}

// The total wire attempts of one batch must stay capped at maxAttempts even
// though the shared transport defaults to MaxRetries=2 per call.
func TestRunTranslateBoxesCapsTotalWireAttempts(t *testing.T) {
	t.Run("transport 429 errors", func(t *testing.T) {
		rt := &captureRoundTripper{handler: func(call int) (int, string) {
			return 429, `{"error":"simulated rate limit"}`
		}}
		tr := newTranslateTestTransport(rt) // MaxRetries stays at the production default 2
		_, attempts, err := runTranslateForTest(tr, nil)
		if err == nil {
			t.Fatal("expected error after exhausting attempts")
		}
		if !strings.Contains(err.Error(), "429") {
			t.Fatalf("error should preserve the provider status, got: %v", err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want maxAttempts=3", attempts)
		}
		// Without the cap, 3 runner attempts x (MaxRetries+1 = 3) transport
		// attempts would have produced 9 billed wire requests.
		if rt.wireCalls() != 3 {
			t.Fatalf("wire calls = %d, want capped at 3 (uncapped would be 9)", rt.wireCalls())
		}
	})

	t.Run("content parse errors", func(t *testing.T) {
		rt := &captureRoundTripper{handler: func(call int) (int, string) {
			return http.StatusOK, openAITextReply(t, "still not json")
		}}
		tr := newTranslateTestTransport(rt)
		_, attempts, err := runTranslateForTest(tr, nil)
		if err == nil || !strings.Contains(err.Error(), "INVALID_JSON_OBJECT") {
			t.Fatalf("expected INVALID_JSON_OBJECT, got: %v", err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
		if rt.wireCalls() != 3 {
			t.Fatalf("wire calls = %d, want 3", rt.wireCalls())
		}
		prompts := rt.userPrompts(t)
		if len(prompts) != 3 {
			t.Fatalf("prompts = %d, want 3", len(prompts))
		}
		if strings.Contains(prompts[0], "[Retry") {
			t.Fatalf("first attempt must not carry feedback: %q", prompts[0])
		}
		for i, want := range []string{"[Retry 2/3]", "[Retry 3/3]"} {
			if !strings.Contains(prompts[i+1], want) {
				t.Fatalf("prompt %d missing %q: %q", i+2, want, prompts[i+1])
			}
		}
		if prompts[1] == prompts[2] {
			t.Fatal("repeated failures must still produce distinct prompts via the attempt counter")
		}
	})
}

// Success on the first attempt must be byte-identical to the old behavior:
// same prompt, same result mapping, same single ledger booking.
func TestRunTranslateBoxesFirstAttemptSuccessUnchanged(t *testing.T) {
	// Uppercase "B1" also proves case-insensitive id matching still maps back
	// onto the caller's original id casing.
	valid := `{"lines":[{"id":"B1","text":"Xin chào"},{"id":"b2","text":"Thế giới"}]}`
	rt := &captureRoundTripper{handler: func(call int) (int, string) {
		return http.StatusOK, openAITextReply(t, valid)
	}}
	tr := newTranslateTestTransport(rt)
	ledger := provider.NewTokenLedger(0, 0)

	got, attempts, err := runTranslateForTest(tr, ledger)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
	if rt.wireCalls() != 1 {
		t.Fatalf("wire calls = %d, want exactly 1", rt.wireCalls())
	}
	if got["b1"] != "Xin chào" || got["b2"] != "Thế giới" || len(got) != 2 {
		t.Fatalf("translations mismatch: %v", got)
	}
	prompts := rt.userPrompts(t)
	if len(prompts) != 1 {
		t.Fatalf("prompts = %d, want 1", len(prompts))
	}
	wantPrompt := "Translate dialogue lines to JSON {\"lines\":[{\"id\":\"...\",\"text\":\"...\"}]}.\nb1: Hello\nb2: World"
	if prompts[0] != wantPrompt {
		t.Fatalf("first-attempt prompt changed:\n got: %q\nwant: %q", prompts[0], wantPrompt)
	}
	p, o, calls, _ := ledger.Totals()
	if calls != 1 || p != 10 || o != 5 {
		t.Fatalf("ledger totals = (%d prompt, %d output, %d calls), want (10, 5, 1)", p, o, calls)
	}
}
