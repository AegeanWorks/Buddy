package think

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientThinkTLSWithInjectedTransport(t *testing.T) {
	cfg := testLLMConfig()
	prompt := []byte(`{"probe":"tls"}`)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"schema\":1,\"recommendation\":\"wait\",\"confidence\":0.4,\"reason\":\"low_energy\"}"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	defer srv.Close()
	baseTransport, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		t.Skip("httptest TLS client transport is not *http.Transport")
	}
	tr := baseTransport.Clone()
	tr.Proxy = nil
	hc := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	c, err := newClientWithHTTPClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL":   srv.URL + "/v1",
		"BUDDY_LLM_MODEL": "tls-model",
	}), hc)
	if err != nil {
		t.Fatalf("newClientWithHTTPClient: %v", err)
	}
	res := c.Think(context.Background(), prompt)
	if !res.OK || res.Recommendation != "wait" || res.Confidence != 0.4 || res.Reason != "low_energy" ||
		res.Model != "tls-model" || res.PromptSHA256 != PromptDigest(prompt) ||
		res.InputTokens != 3 || res.OutputTokens != 1 {
		t.Fatalf("TLS Think result = %+v", res)
	}
}

func TestNewClientAcceptsRemoteHTTPSWhenOptedIn(t *testing.T) {
	cfg := testLLMConfig()
	cfg.LLMAllowRemote = true
	c, err := NewClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL":   "https://example.com/v1",
		"BUDDY_LLM_MODEL": "remote-model",
	}))
	if err != nil {
		t.Fatalf("remote HTTPS with opt-in rejected: %v", err)
	}
	if c.endpoint.String() != "https://example.com/v1/chat/completions" {
		t.Fatalf("remote endpoint = %s", c.endpoint)
	}
}
