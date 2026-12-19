package think

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientThinkLocalhostLoopbackFallback(t *testing.T) {
	cfg := testLLMConfig()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"schema\":1,\"recommendation\":\"self\",\"confidence\":0.5,\"reason\":\"other\"}"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL":   "http://localhost:" + port + "/v1",
		"BUDDY_LLM_MODEL": "localhost-model",
	}))
	if err != nil {
		t.Fatalf("NewClient localhost: %v", err)
	}
	res := c.Think(context.Background(), []byte(`{"probe":"localhost"}`))
	if !res.OK || res.Recommendation != "self" || res.Model != "localhost-model" {
		t.Fatalf("localhost Think result = %+v", res)
	}
}

func TestClientURLParseErrorDoesNotLeakRawURL(t *testing.T) {
	cfg := testLLMConfig()
	secret := "unit-url-secret"
	_, err := NewClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL":   "http://user:" + secret + "@127.0.0.1:bad/v1",
		"BUDDY_LLM_MODEL": "m",
	}))
	if err == nil {
		t.Fatal("malformed URL should fail")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "http://") {
		t.Fatalf("URL parse error leaked raw URL or secret: %v", err)
	}
}
