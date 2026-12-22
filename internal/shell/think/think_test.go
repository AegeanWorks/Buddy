package think

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

func testLLMConfig() config.Config {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	return cfg
}

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestBuildPromptDeterministicAndRedacted(t *testing.T) {
	st := core.NewState()
	st.OrganismID = "buddy-test"
	st.Stage = core.StageAwakeExploring
	st.PendingNotice = "raw-notice-hash"
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "raw-notice-target"
	st.Goals = []core.Goal{
		{ID: "g-1", Mutability: core.GoalMutabilityFixed, Text: "remember " + "pass" + "word=supersecretvalue"},
		{ID: "g-2", Mutability: core.GoalMutabilityFixed, Text: "contact " + "person" + "@example.com"},
	}
	st.Memories = []core.Memory{
		{ID: "m-1", Text: "token " + "sk-" + "abcdefghijklmnopqrstuvwx"},
	}
	p1, err := BuildPrompt(st)
	if err != nil {
		t.Fatalf("BuildPrompt: %v", err)
	}
	p2, err := BuildPrompt(st)
	if err != nil {
		t.Fatalf("BuildPrompt second: %v", err)
	}
	if string(p1) != string(p2) {
		t.Fatal("BuildPrompt is not deterministic")
	}
	if len(p1) > MaxPromptBytes {
		t.Fatalf("prompt len %d > cap %d", len(p1), MaxPromptBytes)
	}
	text := string(p1)
	for _, forbidden := range []string{"supersecretvalue", "example.com", "raw-notice-hash", "raw-notice-target", "preview", "BUDDY_LLM"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("prompt leaked %q: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, `[REDACTED]`) || !strings.Contains(text, `"g-1"`) {
		t.Fatalf("prompt missing redaction or goal id: %s", text)
	}
	var doc map[string]any
	if err := json.Unmarshal(p1, &doc); err != nil {
		t.Fatalf("prompt is not JSON: %v", err)
	}
	if doc["schema_version"] != float64(PromptVersion) {
		t.Fatalf("schema_version = %v", doc["schema_version"])
	}
	if h := PromptDigest(p1); len(h) != 64 {
		t.Fatalf("PromptDigest = %q", h)
	}
}

func TestBuildPromptStaysBoundedWithMaxText(t *testing.T) {
	st := core.NewState()
	for i := 0; i < core.GoalCap; i++ {
		st.Goals = append(st.Goals, core.Goal{ID: "g-" + strings.Repeat("x", 1) + string(rune('a'+i)), Mutability: core.GoalMutabilityFixed, Text: strings.Repeat("g", core.GoalTextMaxRunes)})
	}
	for i := 0; i < core.MemoryCap; i++ {
		st.Memories = append(st.Memories, core.Memory{ID: "m-" + string(rune('a'+i)), Text: strings.Repeat("m", core.MemoryTextMaxRunes)})
	}
	p, err := BuildPrompt(st)
	if err != nil {
		t.Fatalf("BuildPrompt: %v", err)
	}
	if len(p) > MaxPromptBytes {
		t.Fatalf("bounded prompt len = %d > %d", len(p), MaxPromptBytes)
	}
	var doc map[string]any
	if err := json.Unmarshal(p, &doc); err != nil {
		t.Fatalf("bounded prompt invalid JSON: %v", err)
	}
}

func TestParseResponseStrict(t *testing.T) {
	rec, conf, reason, err := ParseResponse(`{"schema":1,"recommendation":"self","confidence":0.75,"reason":"idle_alignment"}`)
	if err != nil || rec != core.LLMRecommendationSelf || conf != 0.75 || reason != core.LLMReasonIdleAlignment {
		t.Fatalf("valid response = %q %v %q %v", rec, conf, reason, err)
	}
	bad := []string{
		"",
		"not json",
		"[]",
		"```json\n{\"schema\":1,\"recommendation\":\"self\",\"confidence\":0.5,\"reason\":\"other\"}\n```",
		"prefix {\"schema\":1,\"recommendation\":\"self\",\"confidence\":0.5,\"reason\":\"other\"}",
		`{"schema":1,"recommendation":"self","confidence":0.5,"reason":"other","extra":1}`,
		`{"schema":1,"recommendation":"self","confidence":0.5}`,
		`{"schema":2,"recommendation":"self","confidence":0.5,"reason":"other"}`,
		`{"schema":1,"recommendation":"bogus","confidence":0.5,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":0.5,"reason":"bogus"}`,
		`{"schema":1,"recommendation":"self","confidence":-0.1,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":1.1,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":"0.5","reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":true,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":null,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":1e999,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":0.5,"reason":"other"}{"x":1}`,
		strings.Repeat(" ", MaxResponseBytes+1),
	}
	for i, s := range bad {
		if _, _, _, err := ParseResponse(s); err == nil {
			t.Fatalf("case %d accepted invalid response %q", i, s)
		}
	}
}

func TestValidateEndpointURL(t *testing.T) {
	ok := []struct {
		raw         string
		allowRemote bool
	}{
		{"http://127.0.0.1:8080/v1", false},
		{"http://localhost:8080/v1", false},
		{"http://[::1]:8080/v1", false},
		{"https://127.0.0.1:8443/v1", false},
		{"https://example.com/v1", true},
		{"http://127.0.0.1:8080/v1", true},
	}
	for _, c := range ok {
		if _, err := validateEndpointURL(c.raw, c.allowRemote); err != nil {
			t.Fatalf("valid endpoint %q (allowRemote=%v) rejected: %v", c.raw, c.allowRemote, err)
		}
	}
	bad := []struct {
		raw         string
		allowRemote bool
	}{
		{"http://example.com/v1", false},
		{"https://example.com/v1", false},
		{"http://example.com/v1", true},
		{"ftp://127.0.0.1/v1", false},
		{"http://user@127.0.0.1/v1", false},
		{"http://127.0.0.1/v1?x=1", false},
		{"http://127.0.0.1/v1#frag", false},
		{"http:///v1", false},
		{"", false},
		{"http://127.0.0.1:bad/v1", false},
	}
	for _, c := range bad {
		if _, err := validateEndpointURL(c.raw, c.allowRemote); err == nil {
			t.Fatalf("invalid endpoint %q (allowRemote=%v) accepted", c.raw, c.allowRemote)
		}
	}
}

func TestNewClientEnvironmentValidation(t *testing.T) {
	cfg := testLLMConfig()
	if _, err := NewClient(cfg, envMap(nil)); err == nil || !strings.Contains(err.Error(), "BUDDY_LLM_URL") {
		t.Fatalf("missing URL error = %v", err)
	}
	if _, err := NewClient(cfg, envMap(map[string]string{"BUDDY_LLM_URL": "http://127.0.0.1:8080/v1"})); err == nil || !strings.Contains(err.Error(), "BUDDY_LLM_MODEL") {
		t.Fatalf("missing model error = %v", err)
	}
	if _, err := NewClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL": "http://127.0.0.1:8080/v1", "BUDDY_LLM_MODEL": "bad\nmodel",
	})); err == nil {
		t.Fatal("control-character model must be rejected")
	}
	for _, key := range []string{
		"line\nbreak", "nul\x00key", "del\x7fkey", "c1\u0085key",
		"zwsp\u200bkey", "sep\u2028key", string([]byte{'k', 0xff}),
	} {
		if _, err := NewClient(cfg, envMap(map[string]string{
			"BUDDY_LLM_URL": "http://127.0.0.1:8080/v1", "BUDDY_LLM_MODEL": "m", "BUDDY_LLM_API_KEY": key,
		})); err == nil {
			t.Fatalf("invalid API key %q must be rejected", key)
		}
	}
	remoteCfg := cfg
	if _, err := NewClient(remoteCfg, envMap(map[string]string{
		"BUDDY_LLM_URL": "https://example.com/v1", "BUDDY_LLM_MODEL": "m",
	})); err == nil {
		t.Fatal("remote endpoint without llm_allow_remote must be rejected")
	}
	remoteCfg.LLMAllowRemote = true
	if _, err := NewClient(remoteCfg, envMap(map[string]string{
		"BUDDY_LLM_URL": "http://example.com/v1", "BUDDY_LLM_MODEL": "m",
	})); err == nil {
		t.Fatal("remote http endpoint must be rejected")
	}
}

func TestClientThinkSuccessAndAuthHeader(t *testing.T) {
	cfg := testLLMConfig()
	prompt := []byte(`{"probe":true}`)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer unit-test-key" {
			t.Errorf("Authorization = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		var req chatRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("request body JSON: %v", err)
		}
		if req.Model != "test-model" || req.Temperature != 0 || req.MaxTokens != MaxOutputTokens || len(req.Messages) != 2 ||
			req.Messages[0].Role != "system" || req.Messages[0].Content != SystemPrompt ||
			req.Messages[1].Role != "user" || req.Messages[1].Content != string(prompt) {
			t.Errorf("chat request = %+v", req)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"schema\":1,\"recommendation\":\"self\",\"confidence\":0.75,\"reason\":\"idle_alignment\"}"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`)
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	c, err := NewClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL":     srv.URL + "/v1",
		"BUDDY_LLM_MODEL":   "test-model",
		"BUDDY_LLM_API_KEY": "unit-test-key",
	}))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	res := c.Think(context.Background(), prompt)
	if !res.OK || res.Recommendation != core.LLMRecommendationSelf || res.Confidence != 0.75 ||
		res.Reason != core.LLMReasonIdleAlignment || res.Failure != "" || res.Model != "test-model" ||
		res.PromptSHA256 != PromptDigest(prompt) || res.InputTokens != 5 || res.OutputTokens != 2 || res.DurationMs < 0 {
		t.Fatalf("Think result = %+v", res)
	}
}

func TestClientThinkFailures(t *testing.T) {
	cfg := testLLMConfig()
	prompt := []byte(`{"probe":true}`)
	newClientFor := func(t *testing.T, srv *httptest.Server) *Client {
		t.Helper()
		c, err := NewClient(cfg, envMap(map[string]string{
			"BUDDY_LLM_URL":   srv.URL + "/v1",
			"BUDDY_LLM_MODEL": "test-model",
		}))
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		return c
	}

	t.Run("http-error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusInternalServerError)
		}))
		defer srv.Close()
		res := newClientFor(t, srv).Think(context.Background(), prompt)
		if res.OK || res.Failure != core.LLMFailureHTTP {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("malformed-body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `not json`)
		}))
		defer srv.Close()
		res := newClientFor(t, srv).Think(context.Background(), prompt)
		if res.OK || res.Failure != core.LLMFailureSchema {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("invalid-content-schema", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"not json"}}]}`)
		}))
		defer srv.Close()
		res := newClientFor(t, srv).Think(context.Background(), prompt)
		if res.OK || res.Failure != core.LLMFailureSchema {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("oversized-response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("x", MaxResponseBytes+1))
		}))
		defer srv.Close()
		res := newClientFor(t, srv).Think(context.Background(), prompt)
		if res.OK || res.Failure != core.LLMFailureSchema {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(200 * time.Millisecond)
		}))
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		res := newClientFor(t, srv).Think(ctx, prompt)
		if res.OK || res.Failure != core.LLMFailureTimeout {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("canceled", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(200 * time.Millisecond)
		}))
		defer srv.Close()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res := newClientFor(t, srv).Think(ctx, prompt)
		if res.OK || res.Failure != core.LLMFailureCanceled {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("redirect-refused", func(t *testing.T) {
		var targetHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			_, _ = io.WriteString(w, `{}`)
		}))
		defer target.Close()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/v1/chat/completions", http.StatusFound)
		}))
		defer srv.Close()
		res := newClientFor(t, srv).Think(context.Background(), prompt)
		if res.OK || res.Failure != core.LLMFailureHTTP {
			t.Fatalf("redirect result = %+v", res)
		}
		if targetHits.Load() != 0 {
			t.Fatalf("redirect target was contacted %d times", targetHits.Load())
		}
	})
}
