package lab

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"slices"
	"testing"
	"time"
)

func TestPublishedRecording(t *testing.T) {
	raw, err := os.ReadFile("testdata/reservation-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Replay(raw)
	if err != nil || !report.Verified {
		t.Fatal(report, err)
	}
	legacy, err := ParseRecording(raw)
	if err != nil || legacy.Engine != LegacyEngine {
		t.Fatal(err)
	}
	legacy.Scenario.Assertions = new(DefaultPolicy(legacy.Scenario))
	raw, _ = json.Marshal(legacy)
	if _, err = Replay(raw); !errors.Is(err, ErrInvalidRecording) {
		t.Fatal(err)
	}
}

func TestBusinessCheckpointsAndReplayIdentity(t *testing.T) {
	s := withFault(basic(), LostResponse, 0)
	s.Assertions = &Policy{1, []Property{
		{ID: "early", Kind: "counter", Target: "inventory", Expected: new(int64(-2)), AfterReceipt: 1},
		{ID: "final", Kind: "counter", Target: "inventory", Expected: new(int64(-2))},
		{ID: "records", Kind: "record-count", Target: "notifications", Expected: new(int64(1))},
		{ID: "required", Kind: "required", Key: "stock"},
		{ID: "never", Kind: "forbidden", Key: "log"},
		{ID: "limit", Kind: "max-attempts", Step: "stock", Expected: new(int64(1))},
		{ID: "end", Kind: "terminal", State: Succeeded},
		{ID: "future", Kind: "counter", Target: "inventory", Expected: new(int64(-4)), AfterReceipt: 4},
	}}
	r, err := RunTrial(s)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"passed", "violated", "passed", "passed", "violated", "violated", "passed", "inconclusive"} {
		if r.Findings[i].Status != want {
			t.Fatalf("%d: %+v", i, r.Findings)
		}
	}
	if *r.Findings[1].Actual != -4 || r.Outcome.Status != Succeeded {
		t.Fatal(r.Findings)
	}
	for _, tc := range []struct {
		path string
		edit func(*Recording)
	}{
		{"scenarioDigest", func(r *Recording) { r.Scenario.Input["unused"] = true }},
		{"findings", func(r *Recording) { r.Findings[0].Status = "violated" }},
		{"outcome", func(r *Recording) { r.Outcome.TimeMS++ }},
		{"events[1]", func(r *Recording) { r.Events[1], r.Events[2] = r.Events[2], r.Events[1] }},
	} {
		raw, _ := json.Marshal(r)
		v, err := ParseRecording(raw)
		if err != nil {
			t.Fatal(err)
		}
		tc.edit(&v)
		raw, _ = json.Marshal(v)
		result, err := Replay(raw)
		if err != nil || result.Verified || result.Mismatch == nil || result.Mismatch.Path != tc.path {
			t.Fatal(tc.path, result, err)
		}
	}
}

func TestConflictAndReuseWithLostResponse(t *testing.T) {
	for _, conflict := range []bool{true, false} {
		s := basic()
		first := s.Steps[0]
		first.Policy, first.OperationKey = Idempotent, "order"
		second := first
		second.ID = "again"
		if conflict {
			second.Value = int64(7)
		}
		s.Steps = []Step{first, second}
		s.ActiveProfile = "loss"
		s.Profiles = []Profile{{"loss", []Fault{{Step: "again", Attempt: 1, Boundary: "before_ack", Kind: LostResponse}}}}
		s.Assertions = &Policy{1, []Property{{ID: "intent", Kind: "consistent-key", Key: "order"}}}
		r, err := RunTrial(s)
		if err != nil || len(r.Receipts) != 1 {
			t.Fatal(err, r)
		}
		if conflict {
			if r.Outcome.Status != Failed || r.Findings[0].Status != "violated" || len(r.Findings[0].EventSeqs) != 2 {
				t.Fatal(r)
			}
		} else {
			if r.Outcome.Status != Succeeded || r.Findings[0].Status != "passed" || !slices.Contains(kinds(r.Events), "response_lost") {
				t.Fatal(r)
			}
			for _, e := range r.Events {
				if e.Step == "again" && e.Attempt == 1 && (e.Kind == "response_received" || e.Kind == "acknowledged") {
					t.Fatal(e)
				}
			}
		}
	}
}

func TestSignedExtremesAndAtomicRollback(t *testing.T) {
	for _, bound := range []int64{math.MinInt64, math.MaxInt64} {
		s := basic()
		st := s.Steps[0]
		st.Value, st.RetryLimit = bound, 0
		next := st
		next.ID = "overflow"
		next.Value = int64(1)
		if bound < 0 {
			next.Value = int64(-1)
		}
		s.Steps = []Step{st, next}
		r := executeTest(t, s)
		if r.Outcome.Status != Failed || len(r.Recording.Receipts) != 1 || r.Outcome.Message != "Counter would overflow a signed 64-bit integer." {
			t.Fatal(r)
		}
		raw, _ := json.Marshal(r.Recording)
		if result, err := Replay(raw); err != nil || !result.Verified {
			t.Fatal(result, err)
		}
	}
	r, err := openRun(t.TempDir(), "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	s := basic()
	if err := r.start("id", "", s, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.effects.Exec("CREATE TRIGGER fail BEFORE INSERT ON receipts BEGIN SELECT RAISE(ABORT,'test'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.apply(s.Steps[0], attempt{value: int64(5)}, 0); err == nil {
		t.Fatal("receipt failure ignored")
	}
	var count int
	if err := r.effects.QueryRow("SELECT count(*) FROM counters").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := r.engine.Exec("CREATE TRIGGER fail BEFORE INSERT ON events BEGIN SELECT RAISE(ABORT,'test'); END"); err != nil {
		t.Fatal(err)
	}
	sim := simulation{runStores: r, scenario: s, seq: 1, workers: make([]bool, 2)}
	if err := sim.startAttempt(job{number: 1}); err == nil {
		t.Fatal("event failure ignored")
	}
	if err := r.engine.QueryRow("SELECT attempts+(SELECT count(*) FROM active) FROM run").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestRejectedExpirationCannotScheduleRetry(t *testing.T) {
	stores, err := openRun(t.TempDir(), "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer stores.close()
	s := basic()
	if err := stores.start("test", "", s, time.Now()); err != nil {
		t.Fatal(err)
	}
	sim := simulation{runStores: stores, scenario: s, seq: 1, workers: make([]bool, 2)}
	if err := sim.startAttempt(job{number: 1}); err != nil {
		t.Fatal(err)
	}
	sim.now = s.Steps[0].TimeoutMS
	before := len(sim.jobs)
	foreign := attempt{number: 1, worker: 2, token: "lease-0001"}
	if err := sim.expireWork(job{number: 1, work: &foreign}); err != nil {
		t.Fatal(err)
	}
	events, err := readEntries[Event](stores.engine, eventRows)
	if err != nil || len(sim.jobs) != before || foreign.settled || !sim.workers[0] || !slices.Equal(kinds(events), []string{"run_started", "attempt_started", "stale_completion"}) {
		t.Fatal(events, err)
	}
}
