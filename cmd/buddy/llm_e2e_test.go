package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

func TestRunLLMEndToEndWithLocalModel(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "10", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatalf("init --llm: %v", err)
	}
	// Pre-seed one Tick with 10 awake seconds so the first real doRun tick is due
	// for a think request without waiting 10 seconds of wall time.
	func() {
		s, _, err := store.Open(eventsPath(state))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := s.AppendGroup([]core.Event{core.Tick{Ts: time.Now().UnixMilli(), Dt: int64(10 * time.Second)}}, nil, true); err != nil {
			t.Fatal(err)
		}
	}()

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer unit-test-key" {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"schema\":1,\"recommendation\":\"self\",\"confidence\":0.5,\"reason\":\"idle_alignment\"}"}}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)
	}))
	defer srv.Close()
	t.Setenv("BUDDY_LLM_URL", srv.URL+"/v1")
	t.Setenv("BUDDY_LLM_MODEL", "test-model")
	t.Setenv("BUDDY_LLM_API_KEY", "unit-test-key")

	runOut, runErr := captureCLI(t, func() error {
		return doRun([]string{"-dir", state, "-world", world, "-interval", "1ms", "-ticks", "2"})
	})
	if runErr != nil {
		t.Fatalf("doRun: %v", runErr)
	}
	for _, bad := range []string{"unit-test-key", "allowed_recommendations", "Bearer "} {
		if strings.Contains(runOut, bad) {
			t.Fatalf("doRun output leaked %q:\\n%s", bad, runOut)
		}
	}
	if requests == 0 {
		t.Fatal("local model server received no think request")
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	seenReq, seenCompleted := false, false
	for _, r := range recs {
		switch r.Event.(type) {
		case core.ThinkRequested:
			seenReq = true
		case core.ThinkCompleted:
			seenCompleted = true
		}
	}
	if !seenReq || !seenCompleted {
		t.Fatalf("log missing think lifecycle: requested=%v completed=%v", seenReq, seenCompleted)
	}
	raw, err := os.ReadFile(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "unit-test-key") || strings.Contains(string(raw), `"prompt"`) {
		t.Fatal("raw API key or prompt leaked into the event log")
	}
	_, st, _, err := readModel(&paths{dir: state, world: world})
	if err != nil {
		t.Fatal(err)
	}
	if st.LLM == nil || st.LLM.Completed != 1 || st.LLM.Pending || st.LLM.LastRecommendation != core.LLMRecommendationSelf {
		t.Fatalf("folded LLM state = %+v", st.LLM)
	}
}
