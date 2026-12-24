package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
)

func TestInitHTTPAdapterFlagsAndUsage(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")

	// Flag coupling: remote/timeout require -world-adapter http; -keep-world requires --force.
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"allow-remote without http", []string{"-dir", filepath.Join(dir, "s1"), "-world", filepath.Join(dir, "w1"), "-world-allow-remote"}},
		{"timeout without http", []string{"-dir", filepath.Join(dir, "s2"), "-world", filepath.Join(dir, "w2"), "-world-timeout-ms", "1000"}},
		{"allow-remote with workspace", []string{"-dir", filepath.Join(dir, "s3"), "-world", filepath.Join(dir, "w3"), "-world-adapter", "workspace", "-world-allow-remote"}},
		{"keep-world without force", []string{"-dir", state, "-world", world, "-keep-world"}},
		{"timeout out of range", []string{"-dir", filepath.Join(dir, "s4"), "-world", filepath.Join(dir, "w4"), "-world-adapter", "http", "-world-timeout-ms", "50"}},
	} {
		err := doInit(tc.args)
		if err == nil {
			t.Fatalf("%s: init accepted invalid flags", tc.name)
		}
		var ue usageError
		if !errors.As(err, &ue) {
			t.Fatalf("%s: error = %v, want usage error", tc.name, err)
		}
	}

	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "http", "-world-allow-remote", "-world-timeout-ms", "3000"}); err != nil {
		t.Fatalf("init http: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorldAdapter != config.WorldAdapterHTTP || !cfg.WorldAllowRemote || cfg.WorldTimeoutMs != 3000 {
		t.Fatalf("persisted http config = %+v", cfg)
	}
	if _, serr := os.Stat(filepath.Join(world, "workspace")); !os.IsNotExist(serr) {
		t.Fatalf("http init created workspace layout: %v", serr)
	}
	// Repeat init with any world flag on an existing organism is an immutable refusal.
	for _, flags := range [][]string{
		{"-dir", state, "-world", world, "-world-adapter", "http"},
		{"-dir", state, "-world", world, "-world-adapter", "http", "-world-timeout-ms", "2000"},
	} {
		err := doInit(flags)
		if err == nil || !strings.Contains(err.Error(), "immutable") {
			t.Fatalf("init %v on existing organism error = %v, want immutable refusal", flags, err)
		}
	}
	out, err := captureCLI(t, func() error { return doInit([]string{"-dir", state, "-world", world}) })
	if err != nil || !strings.Contains(out, "already initialized") {
		t.Fatalf("plain repeat init = %q, %v", out, err)
	}
}

func TestInitForceArchivesWorkspaceStateAndKeepWorld(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "workspace"}); err != nil {
		t.Fatal(err)
	}
	taskPath := filepath.Join(world, "workspace", "inbox", "task.json")
	if err := os.WriteFile(taskPath, []byte(`{"schema":1,"id":"old-task"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// --force without -keep-world archives workspace adapter state transactionally.
	if err := doInit([]string{"-dir", state, "-world", world, "--force", "-world-adapter", "workspace"}); err != nil {
		t.Fatalf("force init: %v", err)
	}
	if _, serr := os.Stat(taskPath); !os.IsNotExist(serr) {
		t.Fatalf("force init left old workspace task in fresh inbox: %v", serr)
	}
	entries, err := os.ReadDir(world)
	if err != nil {
		t.Fatal(err)
	}
	sealed := ""
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "workspace.sealed-") {
			sealed = filepath.Join(world, e.Name())
		}
	}
	if sealed == "" {
		t.Fatalf("force init did not archive workspace dir (entries: %v)", entries)
	}
	archivedTask := filepath.Join(sealed, "inbox", "task.json")
	if raw, err := os.ReadFile(archivedTask); err != nil || string(raw) != `{"schema":1,"id":"old-task"}` {
		t.Fatalf("archived workspace task = %q, %v", raw, err)
	}
	// Fresh adapter layout exists and is empty.
	if ents, err := os.ReadDir(filepath.Join(world, "workspace", "inbox")); err != nil || len(ents) != 0 {
		t.Fatalf("fresh workspace inbox = %v, %v", ents, err)
	}

	// -keep-world preserves adapter state across organism replacement.
	if err := os.WriteFile(taskPath, []byte(`{"schema":1,"id":"keep-task"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world, "--force", "-keep-world", "-world-adapter", "workspace"}); err != nil {
		t.Fatalf("force init -keep-world: %v", err)
	}
	if raw, err := os.ReadFile(taskPath); err != nil || string(raw) != `{"schema":1,"id":"keep-task"}` {
		t.Fatalf("keep-world task = %q, %v", raw, err)
	}
	entries2, _ := os.ReadDir(world)
	sealedCount := 0
	for _, e := range entries2 {
		if strings.HasPrefix(e.Name(), "workspace.sealed-") {
			sealedCount++
		}
	}
	if sealedCount != 1 {
		t.Fatalf("keep-world created extra sealed workspace dirs: %d", sealedCount)
	}

	// --force with a different adapter still archives old workspace state.
	if err := doInit([]string{"-dir", state, "-world", world, "--force"}); err != nil {
		t.Fatalf("force init to default: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(world, "workspace")); !os.IsNotExist(serr) {
		t.Fatalf("force init to default left workspace dir: %v", serr)
	}
	entries3, _ := os.ReadDir(world)
	sealedCount = 0
	for _, e := range entries3 {
		if strings.HasPrefix(e.Name(), "workspace.sealed-") {
			sealedCount++
		}
	}
	if sealedCount != 2 {
		t.Fatalf("force init to default did not archive workspace: sealed=%d", sealedCount)
	}
}

func TestStatusSelfNarrativePlanSurfaces(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-action-loop", "-llm-every-s", "60", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	s, evs, err := store.Open(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	req := core.ThinkRequested{ID: "t-0123456789abcdef", RequestTick: st.TickCount, DeadlineMs: 100000, NextDueAwakeS: 1000}
	st, em, _ := core.Reduce(cfg, st, []core.Event{req})
	reqGroup := append([]core.Event{req}, em...)
	comp := core.ThinkCompleted{
		ID: "t-0123456789abcdef", Recommendation: core.LLMRecommendationSelf, Confidence: 0.8,
		Reason: core.LLMReasonGoalFocus, Model: "m", PromptSHA256: strings.Repeat("a", 64),
		Plan: []string{core.LLMRecommendationSelf, core.PolicyActionWait},
	}
	st, em2, _ := core.Reduce(cfg, st, []core.Event{comp})
	compGroup := append([]core.Event{comp}, em2...)
	sess := session.New(cfg, st)
	tick := core.Tick{Ts: 1000, Dt: 500}
	_, em3, _ := sess.Preview([]core.Event{tick})
	tickGroup := append([]core.Event{tick}, em3...)
	all := append(append(append([]core.Event{}, reqGroup...), compGroup...), tickGroup...)
	if err := s.AppendGroup(all, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Confirm the log folds to a live plan.
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	evs2 := make([]core.Event, 0, len(recs))
	for _, r := range recs {
		evs2 = append(evs2, r.Event)
	}
	folded, _, _ := core.Reduce(cfg, core.NewState(), evs2)
	if folded.Plan == nil || folded.Plan.Next != 0 || len(folded.Plan.Steps) != 2 {
		t.Fatalf("seeded plan state = %+v (%d records)", folded.Plan, len(recs))
	}

	status, err := captureCLI(t, func() error { return doStatus([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(status, "plan = id="+folded.Plan.ID+" goal=none next=0/2 steps=self,wait") {
		t.Fatalf("status missing plan line:\n%s", status)
	}
	var payload struct {
		State struct {
			Plan *core.Plan `json:"plan"`
		} `json:"state"`
	}
	js := status[strings.Index(status, "{"):]
	if err := json.Unmarshal([]byte(js), &payload); err != nil {
		t.Fatalf("status JSON: %v\n%s", err, status)
	}
	if payload.State.Plan == nil || payload.State.Plan.ID != folded.Plan.ID || len(payload.State.Plan.Steps) != 2 {
		t.Fatalf("status JSON plan = %+v", payload.State.Plan)
	}
	self, err := captureCLI(t, func() error { return doSelf([]string{"-dir", state, "-world", world}) })
	if err != nil || !strings.Contains(self, "plan: id="+folded.Plan.ID+" goal=none next=0/2 steps=self,wait") {
		t.Fatalf("self missing plan line (err=%v):\n%s", err, self)
	}
	narr, err := captureCLI(t, func() error { return doNarrative([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatalf("narrative: %v\n%s", err, narr)
	}
	if !strings.Contains(narr, "I adopted 1 plan(s) and executed 0 applied and 0 rejected plan step(s)") ||
		!strings.Contains(narr, "my current plan is "+folded.Plan.ID) {
		t.Fatalf("narrative missing plan claim:\n%s", narr)
	}
}

func TestStatusStateForJSONInvalidPlanStripped(t *testing.T) {
	st := core.NewState()
	st.Plan = &core.Plan{ID: "bad", ThinkID: "bad", Steps: []string{core.LLMRecommendationSelf}, Next: 0, CreatedTick: 0, UpdatedTick: 0}
	view, invalid := statusStateForJSON(st)
	if !invalid || view.Plan != nil {
		t.Fatalf("invalid plan view = %+v invalid=%v", view.Plan, invalid)
	}
	b, err := json.Marshal(map[string]any{"state": view, "plan_invalid": invalid})
	if err != nil || strings.Contains(string(b), `"plan"`) {
		t.Fatalf("invalid plan status JSON: err=%v body=%s", err, b)
	}
}

func TestBootReconcileRemotePlannedIsOrphanedAndStartedUnknown(t *testing.T) {
	hash := strings.Repeat("d", 64)
	reqID := "e-0badf00d01234567"
	setup := func(t *testing.T, started bool) string {
		t.Helper()
		dir := t.TempDir()
		state := filepath.Join(dir, "state")
		world := filepath.Join(dir, "world")
		if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "http"}); err != nil {
			t.Fatal(err)
		}
		s, _, err := store.Open(eventsPath(state))
		if err != nil {
			t.Fatal(err)
		}
		req := core.EffectRequested{ID: reqID, Type: core.WorldEffectRequest, KindName: "noticed", Delivery: core.DeliveryAsync, TaskHash: hash}
		plan := core.EffectPlanned{ID: reqID, Type: core.WorldEffectRequest, Path: "remote:http/" + reqID, ContentHash: "planhash", TaskHash: hash}
		evs := []core.Event{req, plan}
		if started {
			evs = append(evs, core.EffectStarted{ID: reqID})
		}
		if err := s.AppendGroup(evs, nil, true); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if started {
			if err := effect.ReserveLease(state, reqID, time.Unix(1_700_000_000, 0), time.Minute); err != nil {
				t.Fatal(err)
			}
		}
		return state
	}

	// Planned-only remote effect: no local artifact can prove it; boot marks it
	// orphaned (HaltAppend), not a confinement denial.
	state := setup(t, false)
	world := filepath.Join(filepath.Dir(state), "world")
	out, err := captureCLI(t, func() error { return doSimulate([]string{"-dir", state, "-world", world, "-n", "0"}) })
	if err == nil || !strings.Contains(err.Error(), "boot reconciliation halted") {
		t.Fatalf("simulate after planned-only remote effect err = %v (out=%q), want boot halt", err, out)
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	var orphaned *core.EffectDone
	var halted core.HaltReason
	for _, r := range recs {
		switch ev := r.Event.(type) {
		case core.EffectDone:
			if ev.ID == reqID {
				d := ev
				orphaned = &d
			}
		case core.Halted:
			halted = ev.Reason
		}
	}
	if orphaned == nil || orphaned.OK || orphaned.Reason != core.EffectReasonOrphaned || orphaned.TaskHash != hash {
		t.Fatalf("reconciled planned-only remote = %+v", orphaned)
	}
	if halted != core.HaltAppend {
		t.Fatalf("boot halt reason = %v, want HaltAppend", halted)
	}

	// Started + leased remote effect: unverifiable → OutcomeUnknown + HaltUnknown.
	state2 := setup(t, true)
	world2 := filepath.Join(filepath.Dir(state2), "world")
	out2, err := captureCLI(t, func() error { return doSimulate([]string{"-dir", state2, "-world", world2, "-n", "0"}) })
	if err == nil || !strings.Contains(err.Error(), "boot reconciliation halted") {
		t.Fatalf("simulate after started remote effect err = %v (out=%q), want boot halt", err, out2)
	}
	recs2, err := store.ReadSequenced(eventsPath(state2))
	if err != nil {
		t.Fatal(err)
	}
	var unknown *core.OutcomeUnknown
	halted = 0
	for _, r := range recs2 {
		switch ev := r.Event.(type) {
		case core.OutcomeUnknown:
			if ev.ID == reqID {
				u := ev
				unknown = &u
			}
		case core.Halted:
			halted = ev.Reason
		}
	}
	if unknown == nil {
		t.Fatalf("started remote effect not surfaced as OutcomeUnknown")
	}
	if halted != core.HaltUnknown {
		t.Fatalf("boot halt reason = %v, want HaltUnknown", halted)
	}
}

func TestAdapterLayoutCleanupDirs(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(world, 0o755); err != nil {
		t.Fatal(err)
	}
	// Default adapter: no adapter state dirs to clean.
	got, err := adapterLayoutCleanupDirs(config.Default(), world, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("default cleanup dirs = %v, %v; want none", got, err)
	}
	// Workspace with no existing state dir: tracked so a failed layout is cleaned.
	wsCfg := config.Default()
	wsCfg.WorldAdapter = config.WorldAdapterWorkspace
	got, err = adapterLayoutCleanupDirs(wsCfg, world, nil)
	if err != nil || len(got) != 1 || got[0] != filepath.Join(world, "workspace") {
		t.Fatalf("workspace cleanup dirs = %v, %v; want [%s]", got, err, filepath.Join(world, "workspace"))
	}
	// Already tracked (archived): no duplicate.
	got, err = adapterLayoutCleanupDirs(wsCfg, world, got)
	if err != nil || len(got) != 1 {
		t.Fatalf("dedupe cleanup dirs = %v, %v; want len 1", got, err)
	}
	// Pre-existing state dir (e.g. -keep-world): left untouched, not added.
	if err := os.MkdirAll(filepath.Join(world, "workspace"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = adapterLayoutCleanupDirs(wsCfg, world, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("existing workspace cleanup dirs = %v, %v; want none", got, err)
	}
	// HTTP adapter owns no local state dirs.
	httpCfg := config.Default()
	httpCfg.WorldAdapter = config.WorldAdapterHTTP
	got, err = adapterLayoutCleanupDirs(httpCfg, world, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("http cleanup dirs = %v, %v; want none", got, err)
	}
}

func TestInitWorldFlagNoOpOnExistingOrganism(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "workspace"}); err != nil {
		t.Fatal(err)
	}
	// Empty -world-adapter and zero timeout are no-ops; existing organisms stay idempotent.
	for _, flags := range [][]string{
		{"-dir", state, "-world", world, "-world-adapter", ""},
		{"-dir", state, "-world", world, "-world-adapter", "", "-world-timeout-ms", "0"},
	} {
		out, err := captureCLI(t, func() error { return doInit(flags) })
		if err != nil || !strings.Contains(out, "already initialized") {
			t.Fatalf("init %v on existing organism = %q, %v; want already initialized", flags, out, err)
		}
	}

	// -keep-world requires an explicit adapter selection even with --force.
	err := doInit([]string{"-dir", filepath.Join(dir, "s2"), "-world", filepath.Join(dir, "w2"), "--force", "-keep-world"})
	if err == nil || !strings.Contains(err.Error(), "-world-adapter") {
		t.Fatalf("keep-world without adapter error = %v, want usage error", err)
	}
	var ue usageError
	if !errors.As(err, &ue) {
		t.Fatalf("keep-world without adapter error = %v, want usageError", err)
	}
}

func TestFreshWorldOrganismSurfacesAgree(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "http"}); err != nil {
		t.Fatal(err)
	}
	status, err := captureCLI(t, func() error { return doStatus([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(status, "world = adapter=http pending=0 queued=0 submitted=0 results=0 ok=0 failed=0 last_code=none") {
		t.Fatalf("fresh http status missing world line:\n%s", status)
	}
	if !strings.Contains(status, `"world_adapter": "http"`) {
		t.Fatalf("fresh http status JSON missing world_adapter:\n%s", status)
	}
	// Default organism (no adapter, no world state) must not gain a world_adapter field.
	plainDir := t.TempDir()
	plainState := filepath.Join(plainDir, "state")
	plainWorld := filepath.Join(plainDir, "world")
	if err := doInit([]string{"-dir", plainState, "-world", plainWorld}); err != nil {
		t.Fatal(err)
	}
	plainStatus, err := captureCLI(t, func() error { return doStatus([]string{"-dir", plainState, "-world", plainWorld}) })
	if err != nil {
		t.Fatalf("plain status: %v", err)
	}
	if strings.Contains(plainStatus, "world_adapter") || strings.Contains(plainStatus, "world =") {
		t.Fatalf("default organism status exposed world fields:\n%s", plainStatus)
	}
	self, err := captureCLI(t, func() error { return doSelf([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatalf("self: %v", err)
	}
	if !strings.Contains(self, "world: adapter=http submitted=0 results=0 ok=0 failed=0 pending=0 queued=0 last_code=none") {
		t.Fatalf("fresh http self missing world line:\n%s", self)
	}
	sim, err := captureCLI(t, func() error {
		return doSimulate([]string{"-dir", state, "-world", world, "-n", "0"})
	})
	if err != nil {
		t.Fatalf("simulate: %v\n%s", err, sim)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(sim), &summary); err != nil {
		t.Fatalf("simulate JSON: %v\n%s", err, sim)
	}
	wmap, ok := summary["world"].(map[string]any)
	if !ok || wmap["adapter"] != "http" || wmap["submitted"].(float64) != 0 || wmap["pending"].(float64) != 0 ||
		wmap["queued"].(float64) != 0 || wmap["results"].(float64) != 0 {
		t.Fatalf("fresh http simulate world summary = %+v", summary["world"])
	}
}

func TestExpectedCanceledSettlePredicate(t *testing.T) {
	cancelErr := errors.New("halted: effect canceled")
	if !isExpectedCanceledSettle(cancelErr, core.ModeHalt) {
		t.Fatal("halted canceled settle not recognized")
	}
	if isExpectedCanceledSettle(cancelErr, core.ModeAwake) {
		t.Fatal("awake canceled settle wrongly ignored")
	}
	if isExpectedCanceledSettle(errors.New("halted: effect failed (denied)"), core.ModeHalt) {
		t.Fatal("non-cancel settle error wrongly ignored")
	}
	if isExpectedCanceledSettle(nil, core.ModeHalt) {
		t.Fatal("nil error wrongly classified")
	}
}
