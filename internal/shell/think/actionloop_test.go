package think

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
)

func actionLoopTestConfig() config.Config {
	cfg := testLLMConfig()
	cfg.LLMActionLoop = true
	return cfg
}

func TestBuildPromptForAdvisoryIsByteIdentical(t *testing.T) {
	st := core.NewState()
	st.OrganismID = "buddy-advisory"
	st.Stage = core.StageAwakeExploring
	st.AwakeSeconds = 30
	st.IdleSeconds = 5
	st.IdleWindowS = 180
	st.Goals = []core.Goal{{ID: "g-1", Mutability: core.GoalMutabilityFixed, Text: "stay curious"}}
	want, err := BuildPrompt(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []config.Config{config.Default(), testLLMConfig()} {
		got, err := BuildPromptFor(st, cfg)
		if err != nil {
			t.Fatalf("BuildPromptFor: %v", err)
		}
		if string(got) != string(want) {
			t.Fatalf("advisory BuildPromptFor changed prompt bytes:\n got=%s\nwant=%s", got, want)
		}
	}
}

func TestBuildPromptForActionLoopAddsClosedFeatures(t *testing.T) {
	cfg := actionLoopTestConfig()
	cfg.HabitatEnabled = true
	cfg.WorldAdapter = config.WorldAdapterWorkspace

	st := core.NewState()
	st.OrganismID = "buddy-loop"
	st.Stage = core.StageAwakeExploring
	st.AwakeSeconds = 12
	st.IdleSeconds = 5
	st.IdleWindowS = 180
	st.PendingNotice = strings.Repeat("a", 64)
	st.PendingSource = core.WorldSourceWorkspace
	st.Habitat = &habitat.State{Place: habitat.PlaceGrove, Hunger: 0.6, Carrying: 1, GroveYield: 1}
	st.World = &core.WorldState{
		Submitted:      2,
		Results:        1,
		OK:             1,
		LastResultCode: "done",
		Pending:        []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: strings.Repeat("b", 64)}},
		Queued:         []string{strings.Repeat("c", 64)},
	}

	p, err := BuildPromptFor(st, cfg)
	if err != nil {
		t.Fatalf("BuildPromptFor: %v", err)
	}
	if len(p) > MaxPromptBytes {
		t.Fatalf("prompt len %d > cap", len(p))
	}
	if strings.Contains(string(p), strings.Repeat("a", 64)) || strings.Contains(string(p), strings.Repeat("c", 64)) {
		t.Fatalf("prompt leaked raw notice/task hash: %s", p)
	}
	var doc map[string]any
	if err := json.Unmarshal(p, &doc); err != nil {
		t.Fatalf("prompt JSON: %v", err)
	}
	if doc["schema_version"] != float64(ActionLoopPromptVersion) {
		t.Fatalf("schema_version = %v, want %d", doc["schema_version"], ActionLoopPromptVersion)
	}
	recs := toStrings(doc["allowed_recommendations"])
	for _, want := range []string{"noticed", "self", "rest", "wait", "abstain", "move", "forage", "eat", "journal", "reply", "world_request"} {
		if !contains(recs, want) {
			t.Fatalf("allowed_recommendations missing %q: %v", want, recs)
		}
	}
	// Feature-derived actions: a workspace notice is pending, so notice intents
	// (noticed/journal/world_request) are legal, but self (needs no pending
	// notice) and reply (needs a social peer) are not; plan is legal (no active plan).
	actions := toStrings(doc["allowed_actions"])
	for _, want := range []string{"noticed", "journal", "world_request", "rest", "wait", "abstain", "move", "forage", "eat", "plan"} {
		if !contains(actions, want) {
			t.Fatalf("allowed_actions missing %q: %v", want, actions)
		}
	}
	for _, notWant := range []string{"self", "reply"} {
		if contains(actions, notWant) {
			t.Fatalf("allowed_actions wrongly advertised %q for pending workspace notice: %v", notWant, actions)
		}
	}
	reasons := toStrings(doc["allowed_reasons"])
	for _, want := range []string{"hunger", "world_task"} {
		if !contains(reasons, want) {
			t.Fatalf("allowed_reasons missing %q: %v", want, reasons)
		}
	}
	if doc["pending_notice_kind"] != "workspace" {
		t.Fatalf("pending_notice_kind = %v", doc["pending_notice_kind"])
	}
	if doc["idle_window_elapsed"] != false {
		t.Fatalf("idle_window_elapsed = %v, want false", doc["idle_window_elapsed"])
	}
	hab, ok := doc["habitat"].(map[string]any)
	if !ok || hab["place"] != "grove" || hab["carrying"].(float64) != 1 || hab["grove_yield"].(float64) != 1 || hab["regrowing"] != false {
		t.Fatalf("habitat summary = %v", doc["habitat"])
	}
	world, ok := doc["world"].(map[string]any)
	if !ok || world["adapter"] != "workspace" || world["pending"].(float64) != 1 ||
		world["queued"].(float64) != 1 || world["last_result_code"] != "done" {
		t.Fatalf("world summary = %v", doc["world"])
	}

	// Feature-derived: without habitat, body actions are not advertised.
	noHab := actionLoopTestConfig()
	p2, err := BuildPromptFor(st, noHab)
	if err != nil {
		t.Fatal(err)
	}
	var doc2 map[string]any
	if err := json.Unmarshal(p2, &doc2); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"move", "forage", "eat"} {
		if contains(toStrings(doc2["allowed_actions"]), body) {
			t.Fatalf("habitat-disabled prompt advertised %q: %s", body, p2)
		}
	}
	if _, hasHab := doc2["habitat"]; hasHab {
		t.Fatalf("habitat-disabled prompt included habitat summary: %s", p2)
	}
	if _, hasWorld := doc2["world"]; hasWorld {
		t.Fatalf("adapter-disabled prompt included world summary: %s", p2)
	}

	// Idle window elapsed and pending source variants.
	elapsed := st
	elapsed.IdleSeconds = 200
	elapsed.PendingSource = "social"
	elapsed.PendingFrom = "peer-a"
	elapsed.Habitat = &habitat.State{Place: habitat.PlaceGrove, Hunger: 0.6, GroveYield: 1, RegrowS: 10}
	p3, err := BuildPromptFor(elapsed, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc3 map[string]any
	if err := json.Unmarshal(p3, &doc3); err != nil {
		t.Fatal(err)
	}
	if doc3["idle_window_elapsed"] != true || doc3["pending_notice_kind"] != "social" {
		t.Fatalf("elapsed/social prompt = %s", p3)
	}
	if doc3["habitat"].(map[string]any)["regrowing"] != true {
		t.Fatalf("regrowing habitat summary = %v", doc3["habitat"])
	}
	// None pending notices and invalid habitat state are summarized safely.
	none := core.NewState()
	none.OrganismID = "buddy-loop"
	none.Habitat = &habitat.State{Place: habitat.Place(7)}
	p4, err := BuildPromptFor(none, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc4 map[string]any
	if err := json.Unmarshal(p4, &doc4); err != nil {
		t.Fatal(err)
	}
	if doc4["pending_notice_kind"] != "none" {
		t.Fatalf("none pending_notice_kind = %v", doc4["pending_notice_kind"])
	}
	if _, hasHab := doc4["habitat"]; hasHab {
		t.Fatalf("invalid habitat state was summarized: %s", p4)
	}
	noneActions := toStrings(doc4["allowed_actions"])
	if !contains(noneActions, "self") || contains(noneActions, "noticed") || contains(noneActions, "world_request") {
		t.Fatalf("no-notice allowed_actions = %v", noneActions)
	}

	// Active plan: plan is no longer advertised, and the remaining steps are
	// exposed (closed action names only).
	planned := none
	planned.Plan = &core.Plan{
		ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", GoalID: "g-learn",
		Steps: []string{core.LLMRecommendationSelf, core.LLMRecommendationJournal}, Next: 1,
		CreatedTick: 1, UpdatedTick: 1,
	}
	p5, err := BuildPromptFor(planned, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc5 map[string]any
	if err := json.Unmarshal(p5, &doc5); err != nil {
		t.Fatal(err)
	}
	if doc5["plan_active"] != true || doc5["plan_goal_id"] != "g-learn" {
		t.Fatalf("plan prompt fields = %v / %v", doc5["plan_active"], doc5["plan_goal_id"])
	}
	if rem := toStrings(doc5["plan_remaining_steps"]); len(rem) != 1 || rem[0] != "journal" {
		t.Fatalf("plan_remaining_steps = %v, want [journal]", rem)
	}
	if contains(toStrings(doc5["allowed_actions"]), "plan") {
		t.Fatalf("active plan still advertised plan: %v", doc5["allowed_actions"])
	}
}

func toStrings(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestParseResponseActionLoopStrict(t *testing.T) {
	good := []struct {
		content string
		rec     string
		conf    float64
		reason  string
		plan    []string
		goalID  string
	}{
		{`{"schema":3,"recommendation":"move","confidence":0.8,"reason":"hunger"}`, core.LLMRecommendationMove, 0.8, core.LLMReasonHunger, nil, ""},
		{`{"schema":3,"recommendation":"eat","confidence":0.8,"reason":"hunger"}`, core.LLMRecommendationEat, 0.8, core.LLMReasonHunger, nil, ""},
		{`{"schema":3,"recommendation":"noticed","confidence":0.8,"reason":"world_task"}`, core.LLMRecommendationNoticed, 0.8, core.LLMReasonWorldTask, nil, ""},
		{`{"schema":3,"recommendation":"self","confidence":0.5,"reason":"idle_alignment"}`, core.LLMRecommendationSelf, 0.5, core.LLMReasonIdleAlignment, nil, ""},
		{`{"schema":3,"recommendation":"journal","confidence":0.7,"reason":"novelty_pending"}`, core.LLMRecommendationJournal, 0.7, core.LLMReasonNoveltyPending, nil, ""},
		{`{"schema":3,"recommendation":"reply","confidence":0.7,"reason":"world_task"}`, core.LLMRecommendationReply, 0.7, core.LLMReasonWorldTask, nil, ""},
		{`{"schema":3,"recommendation":"world_request","confidence":0.7,"reason":"world_task"}`, core.LLMRecommendationWorldRequest, 0.7, core.LLMReasonWorldTask, nil, ""},
		{`{"schema":3,"recommendation":"self","confidence":0.7,"reason":"goal_focus","plan":["noticed","self"],"goal_id":"g-learn"}`, core.LLMRecommendationSelf, 0.7, core.LLMReasonGoalFocus, []string{"noticed", "self"}, "g-learn"},
	}
	for _, g := range good {
		resp, err := ParseResponseFull(g.content, true)
		if err != nil || resp.Recommendation != g.rec || resp.Confidence != g.conf || resp.Reason != g.reason ||
			!reflect.DeepEqual(resp.Plan, g.plan) || resp.GoalID != g.goalID {
			t.Fatalf("ParseResponseFull(%s) = %+v %v", g.content, resp, err)
		}
		rec, conf, reason, err := ParseResponseFor(g.content, true)
		if err != nil || rec != g.rec || conf != g.conf || reason != g.reason {
			t.Fatalf("ParseResponseFor(%s) = %q %v %q %v", g.content, rec, conf, reason, err)
		}
	}
	badAction := []string{
		"",
		`{"schema":1,"recommendation":"move","confidence":0.8,"reason":"hunger"}`,
		`{"schema":2,"recommendation":"move","confidence":0.8,"reason":"hunger"}`,
		`{"schema":3,"recommendation":"bogus","confidence":0.8,"reason":"hunger"}`,
		`{"schema":3,"recommendation":"move","confidence":0.8,"reason":"bogus"}`,
		`{"schema":3,"recommendation":"move","confidence":0.8}`,
		`{"schema":3,"recommendation":"move","confidence":0.8,"reason":"hunger","extra":1}`,
		`{"schema":3,"recommendation":"move","confidence":1.5,"reason":"hunger"}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","plan":[]}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","plan":["noticed","self","journal","reply","world_request"]}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","plan":["abstain"]}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","plan":["bogus"]}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","plan":null}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","plan":"noticed"}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","goal_id":""}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","goal_id":"bad id"}`,
		`{"schema":3,"recommendation":"self","confidence":0.8,"reason":"other","plan":["self"],"plan":["noticed"]}`,
	}
	for _, s := range badAction {
		if _, err := ParseResponseFull(s, true); err == nil {
			t.Fatalf("ParseResponseFull(actionLoop=true) accepted %q", s)
		}
	}
	// Schema 3 and plan/goal_id are rejected for advisory prompts; new intents
	// remain rejected in schema 1 (advisory vocabulary).
	badAdvisory := []string{
		`{"schema":3,"recommendation":"self","confidence":0.5,"reason":"other"}`,
		`{"schema":2,"recommendation":"self","confidence":0.5,"reason":"other"}`,
		`{"schema":1,"recommendation":"move","confidence":0.5,"reason":"hunger"}`,
		`{"schema":1,"recommendation":"move","confidence":0.5,"reason":"other"}`,
		`{"schema":1,"recommendation":"journal","confidence":0.5,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":0.5,"reason":"other","plan":["self"]}`,
		`{"schema":1,"recommendation":"self","confidence":0.5,"reason":"other","goal_id":"g-1"}`,
	}
	for _, s := range badAdvisory {
		if _, err := ParseResponseFull(s, false); err == nil {
			t.Fatalf("ParseResponseFull(advisory) accepted %q", s)
		}
		if _, _, _, err := ParseResponse(s); err == nil {
			t.Fatalf("ParseResponse accepted %q", s)
		}
	}
}

func TestClientThinkActionLoopUsesSchema2(t *testing.T) {
	cfg := actionLoopTestConfig()
	prompt := []byte(`{"probe":true}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req chatRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("request JSON: %v", err)
		}
		if len(req.Messages) != 2 || req.Messages[0].Content != SystemPromptActionLoop || req.Messages[1].Content != string(prompt) {
			t.Errorf("action-loop system prompt not sent: %+v", req.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"schema\":3,\"recommendation\":\"forage\",\"confidence\":0.85,\"reason\":\"hunger\",\"plan\":[\"noticed\",\"forage\"],\"goal_id\":\"g-learn\"}"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`)
	}))
	defer srv.Close()
	c, err := NewClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL":   srv.URL + "/v1",
		"BUDDY_LLM_MODEL": "test-model",
	}))
	if err != nil {
		t.Fatal(err)
	}
	res := c.Think(context.Background(), prompt)
	if !res.OK || res.Recommendation != core.LLMRecommendationForage || res.Reason != core.LLMReasonHunger ||
		res.PromptSHA256 != PromptDigestFor(SystemPromptActionLoop, prompt) ||
		!reflect.DeepEqual(res.Plan, []string{"noticed", "forage"}) || res.GoalID != "g-learn" {
		t.Fatalf("action-loop Think result = %+v", res)
	}
	if res.PromptSHA256 == PromptDigest(prompt) {
		t.Fatal("action-loop digest used the advisory system prompt")
	}

	// A schema-1 advisory response is rejected in action-loop mode.
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"schema\":1,\"recommendation\":\"self\",\"confidence\":0.75,\"reason\":\"idle_alignment\"}"}}]}`)
	}))
	defer srv1.Close()
	c1, err := NewClient(cfg, envMap(map[string]string{
		"BUDDY_LLM_URL":   srv1.URL + "/v1",
		"BUDDY_LLM_MODEL": "test-model",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if res := c1.Think(context.Background(), prompt); res.OK || res.Failure != core.LLMFailureSchema {
		t.Fatalf("action-loop client accepted schema-1 response: %+v", res)
	}
}
