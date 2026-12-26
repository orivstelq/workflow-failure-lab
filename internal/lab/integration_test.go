package lab

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func basic() Scenario {
	return Scenario{
		Version: 1, Name: "Warehouse fixture", Workers: 2, Input: map[string]any{"delta": json.Number("-2")},
		Steps: []Step{
			{ID: "stock", Action: Increment, Target: "inventory", Value: map[string]any{"$ref": "/input/delta"},
				Policy: NonIdempotent, DurationMS: 5, TimeoutMS: 20, RetryLimit: 1, BackoffMS: 2},
			{ID: "log", Action: Append, Target: "notifications", Value: map[string]any{"remaining": map[string]any{"$ref": "/steps/stock/value"}},
				Policy: Idempotent, DurationMS: 2, TimeoutMS: 20},
		},
		Profiles: []Profile{},
	}
}

func withFault(s Scenario, kind string, delay int64) Scenario {
	s.ActiveProfile = "Fault"
	s.Profiles = []Profile{{Name: s.ActiveProfile, Faults: []Fault{
		{Step: s.Steps[0].ID, Attempt: 1, Kind: kind, Boundary: boundaries[kind], DelayMS: delay},
	}}}
	return s
}

func workspace(t *testing.T) *Workspace {
	t.Helper()
	w, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w
}

func executeTest(t *testing.T, s Scenario) RunDetail {
	t.Helper()
	result, err := workspace(t).Run(s, "")
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func kinds(events []Event) []string {
	out := make([]string, 0, len(events))
	for _, event := range events {
		out = append(out, event.Kind)
	}
	return out
}

func TestCommitBeforeAcknowledgmentAndDeduplication(t *testing.T) {
	for _, kind := range []string{CrashAfterCommit, LostResponse, DuplicateDelivery} {
		for _, policy := range []string{Idempotent, NonIdempotent} {
			t.Run(kind+"/"+policy, func(t *testing.T) {
				s := withFault(basic(), kind, 0)
				s.Steps[0].Policy = policy
				run := executeTest(t, s)
				expected, result := 3, `{"remaining":-4}`
				if policy == Idempotent {
					expected, result = 2, `{"remaining":-2}`
				}
				receipts := run.Recording.Receipts
				if kind == DuplicateDelivery && policy == NonIdempotent {
					// The engine accepts the first reply. The second delivery still commits.
					result = `{"remaining":-2}`
				}
				if run.Outcome.Status != Succeeded || len(receipts) != expected {
					t.Fatalf("outcome %v, receipts %v", run.Outcome, receipts)
				}
				if actual := string(receipts[len(receipts)-1].Payload); actual != result {
					t.Fatalf("payload = %s, want %s", actual, result)
				}
				if expected == 3 && string(receipts[1].Result) != `{"value":-4}` {
					t.Fatalf("second target mutation missing: %+v", receipts[1])
				}
				if policy == Idempotent && !slices.Contains(kinds(run.Recording.Events), "receipt_reused") {
					t.Fatal("missing original receipt reuse observation")
				}
				if kind != DuplicateDelivery {
					observed := "worker_crash"
					if kind == LostResponse {
						observed = "response_lost"
					}
					for _, event := range run.Recording.Events {
						if event.Step == "stock" && event.Attempt == 1 && event.Kind == "acknowledged" {
							t.Fatal("first attempt must lack acknowledgement")
						}
						if event.Kind == observed && event.Receipt != receipts[0].Seq {
							t.Fatalf("wrong receipt evidence for %s: %+v", observed, event)
						}
					}
					if !slices.Contains(kinds(run.Recording.Events), observed) {
						t.Fatalf("missing %s", observed)
					}
				}
			})
		}
	}
}

func TestIdempotencyKeyRejectsDifferentPayload(t *testing.T) {
	s := basic()
	first := s.Steps[0]
	first.Policy, first.OperationKey = Idempotent, "event"
	second := first
	second.ID, second.Value, second.RetryLimit = "again", json.Number("7"), 0
	s.Steps = []Step{first, second, s.Steps[1]}
	run := executeTest(t, s)
	if run.Outcome.Status != Failed || !strings.Contains(run.Outcome.Message, "different input") || len(run.Recording.Receipts) != 1 || run.Attempts != 2 {
		t.Fatalf("unexpected result: %#v", run)
	}
}

func TestStaleAcknowledgmentWhileRetryHoldsLease(t *testing.T) {
	s := withFault(basic(), LateCompletion, 24)
	run := executeTest(t, s)
	events := run.Recording.Events
	retry, stale, ack := -1, -1, -1
	for i, e := range events {
		switch {
		case e.Step == "stock" && e.Attempt == 2 && e.Kind == "attempt_started":
			retry = i
		case e.Step == "stock" && e.Attempt == 1 && e.Kind == "stale_completion":
			stale = i
		case e.Step == "stock" && e.Attempt == 2 && e.Kind == "acknowledged":
			ack = i
		}
	}
	if retry < 0 || stale <= retry || ack <= stale || run.Outcome.Status != Succeeded {
		t.Fatalf("missing ordered retry, stale completion and ack: %+v", events)
	}
	old, replacement := events[stale], events[ack]
	receipts := run.Recording.Receipts
	if old.Token == replacement.Token || len(receipts) != 3 || receipts[0].Token != old.Token || old.Receipt != receipts[0].Seq {
		t.Fatalf("stale completion lost its independent target evidence: %+v", receipts)
	}
}

func TestPersistedFenceRejectsMismatchedTokenAndExpiredLease(t *testing.T) {
	dir := t.TempDir()
	r, err := openRun(dir, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	s := basic()
	if err := r.start("test", "", s, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	sim := simulation{runStores: r, scenario: s, seq: 1, workers: make([]bool, s.Workers)}
	if err := sim.startAttempt(job{number: 1}); err != nil {
		t.Fatal(err)
	}
	cases := []attempt{{number: 2, worker: 1, token: "lease-0001"}, {number: 1, worker: 1, token: "lease-wrong"}, {number: 1, worker: 1, token: "lease-0001"}, {number: 1, worker: 2, token: "lease-0001"}}
	for i, a := range cases {
		sim.now = int64(i)
		if i == 2 {
			sim.now = s.Steps[0].TimeoutMS
		}
		got, err := sim.settle("acknowledged", s.Steps[0], &a, actionResult{})
		if err != nil || got {
			t.Fatalf("case %d accepted=%v err=%v", i, got, err)
		}
	}
	var token string
	if err := r.engine.QueryRow("SELECT token FROM active WHERE step = ?", "stock").Scan(&token); err != nil || token != "lease-0001" {
		t.Fatalf("fence was altered: %q %v", token, err)
	}
}

func TestTimeoutAbortAndExhaustion(t *testing.T) {
	t.Run("timeout wins tie", func(t *testing.T) {
		s := basic()
		s.Steps[0].DurationMS, s.Steps[0].RetryLimit = s.Steps[0].TimeoutMS, 0
		r := executeTest(t, s)
		got := kinds(r.Recording.Events)
		want := []string{"run_started", "attempt_started", "lease_timeout", "attempt_timed_out", "work_aborted", "retry_exhausted", "run_failed"}
		if !slices.Equal(got, want) || r.Attempts != 1 || len(r.Recording.Receipts) != 0 || r.Outcome.Status != Failed {
			t.Fatalf("events %v, outcome %v", got, r.Outcome)
		}
	})
	t.Run("abort before lease expiration", func(t *testing.T) {
		s := withFault(basic(), BeforeAction, 0)
		s.Steps[0].RetryLimit = 0
		r := executeTest(t, s)
		got := kinds(r.Recording.Events)
		want := []string{"run_started", "attempt_started", "failure_before_action", "attempt_aborted", "retry_exhausted", "run_failed"}
		if !slices.Equal(got, want) || r.Outcome.TimeMS != 0 || r.Attempts != 1 {
			t.Fatalf("events %v, outcome %v", got, r.Outcome)
		}
	})
	t.Run("retry exhaustion prevents downstream start", func(t *testing.T) {
		s := withFault(basic(), BeforeAction, 0)
		s.Profiles[0].Faults = append(s.Profiles[0].Faults, Fault{Step: "stock", Attempt: 2, Kind: BeforeAction, Boundary: "before_action"})
		r := executeTest(t, s)
		if r.Outcome.Status != Failed || r.Attempts != 2 || len(r.Recording.Receipts) != 0 {
			t.Fatalf("outcome %v, attempts %d, receipts %v", r.Outcome, r.Attempts, r.Recording.Receipts)
		}
	})
	t.Run("single worker delays dispatch until free", func(t *testing.T) {
		s := withFault(basic(), LateCompletion, 24)
		s.Workers = 1
		r := executeTest(t, s)
		var dispatchTime int64
		for _, event := range r.Recording.Events {
			if event.Kind == "attempt_started" && event.Step == "stock" && event.Attempt == 2 {
				dispatchTime = event.TimeMS
			}
		}
		if dispatchTime != 24 || !slices.Contains(kinds(r.Recording.Events), "worker_queued") {
			t.Fatalf("dispatch time = %d, events = %+v", dispatchTime, r.Recording.Events)
		}
	})
}

func TestInvalidInputPreservesWorkspace(t *testing.T) {
	w := workspace(t)
	s := basic()
	s.Steps[0].Value = map[string]any{"$ref": "/steps/log/index"}
	s.Steps[1].Target = "../outside"
	s.Workers = 0
	_, err := w.Save("", 0, s)
	var fields ValidationError
	if !errors.As(err, &fields) {
		t.Fatalf("expected field errors, got %v", err)
	}
	for _, want := range []string{"workers", "steps.0.value", "steps.1.target"} {
		if !slices.ContainsFunc(fields, func(f FieldError) bool { return f.Path == want }) {
			t.Fatalf("missing %s: %v", want, fields)
		}
	}
	if _, err := w.Run(s, ""); !errors.As(err, &fields) {
		t.Fatalf("invalid run accepted: %v", err)
	}
	runs, err := w.Runs()
	if err != nil || len(runs) != 0 {
		t.Fatalf("unexpected run state: %v %v", runs, err)
	}
}

func TestCommittedTargetSurvivesProcessDeathBeforeEngineAck(t *testing.T) {
	w := workspace(t)
	id := newID()
	dir := filepath.Join(w.path, "runs", id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTargetCommitHelper$")
	cmd.Env = append(os.Environ(), "WFLAB_TEST_CRASH_DIR="+dir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		ready <- strings.TrimSpace(line)
	}()
	select {
	case line := <-ready:
		if line != "target committed" {
			t.Fatalf("helper did not commit: %q", line)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timeout waiting for target commit")
	}
	// Even a second workspace process must leave a live run alone.
	during, err := Open(w.path)
	if err != nil {
		t.Fatal(err)
	}
	live, err := during.Inspect(id)
	during.Close()
	if err != nil || live.Outcome.Status != Running {
		t.Fatalf("active writer was mistaken for an interrupted run: %+v %v", live.Outcome, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("expected the helper to die by signal")
	}
	r, err := openRun(dir, "ro")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := r.read()
	var active string
	fenceErr := r.engine.QueryRow("SELECT token FROM active WHERE step = ?", "stock").Scan(&active)
	var inventory int64
	counterErr := r.effects.QueryRow("SELECT value FROM counters WHERE target = ?", "inventory").Scan(&inventory)
	r.close()
	if err != nil || fenceErr != nil || counterErr != nil || active != "lease-0001" || inventory != -2 ||
		len(raw.Recording.Receipts) != 1 || !slices.Equal(kinds(raw.Recording.Events), []string{"run_started", "attempt_started"}) {
		t.Fatalf("counter=%d token=%s events=%+v receipts=%+v errors=%v %v %v", inventory, active,
			raw.Recording.Events, raw.Recording.Receipts, err, fenceErr, counterErr)
	}
	recovered, err := Open(w.path)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	got, err := recovered.Inspect(id)
	if err != nil || got.Outcome.Status != Incomplete || got.Outcome.TimeMS != 5 || len(got.Recording.Receipts) != 1 {
		t.Fatalf("bad recovered run: %v %v", got.Outcome, err)
	}
	if _, err := recovered.Export(id); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("interrupted run produced a completed recording: %v", err)
	}
}

func TestTargetCommitHelper(t *testing.T) {
	dir := os.Getenv("WFLAB_TEST_CRASH_DIR")
	if dir == "" {
		t.Skip("subprocess helper")
	}
	lock, err := lockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	r, err := openRun(dir, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	s := basic()
	id := filepath.Base(dir)
	if err := r.start(id, "", s, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	sim := simulation{runStores: r, scenario: s, seq: 1, workers: make([]bool, s.Workers), results: make(map[string]any)}
	if err := sim.startAttempt(job{number: 1}); err != nil {
		t.Fatal(err)
	}
	var work *attempt
	for _, j := range sim.jobs {
		if j.phase == complete {
			work = j.work
		}
	}
	result, err := r.apply(s.Steps[0], *work, 5)
	if err != nil || result.receipt != 1 {
		t.Fatalf("target failed: %+v, %v", result, err)
	}
	fmt.Println("target committed")
	time.Sleep(time.Minute)
	t.Fatal("parent failed to terminate the helper")
}

func TestParseRecording(t *testing.T) {
	scenario, err := Example()
	if err != nil {
		t.Fatal(err)
	}
	valid := executeTest(t, scenario).Recording
	for _, tc := range []struct {
		name string
		edit func(*Recording)
		want error
	}{
		{"version", func(r *Recording) { r.Version++ }, ErrInvalidRecording},
		{"engine", func(r *Recording) { r.Engine = "unknown" }, ErrInvalidRecording},
		{"running", func(r *Recording) { r.Outcome.Status = Running }, ErrIncomplete},
		{"incomplete", func(r *Recording) { r.Outcome.Status = Incomplete }, ErrIncomplete},
		{"unknown outcome", func(r *Recording) { r.Outcome.Status = "unknown" }, ErrIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := valid
			tc.edit(&record)
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseRecording(raw); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestCompareRecordingsUsesSuppliedEvidence(t *testing.T) {
	left := executeTest(t, withFault(basic(), CrashAfterCommit, 0)).Recording
	right := left
	right.Receipts = slices.Clone(left.Receipts)
	right.Receipts[0].Policy = Idempotent
	right.Receipts[1].Payload = json.RawMessage(`-99`)

	got := CompareRecordings(left, right)
	if got.FirstTraceDifference == nil || got.FirstTraceDifference.Path != "receipts[1]" ||
		string(got.RightReceipts[1].Payload) != "-99" || got.RightReceipts[0].Policy != Idempotent {
		t.Fatalf("unexpected comparison: %+v", got)
	}
	raw, err := json.Marshal(right)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := Replay(raw)
	if err != nil || replay.Mismatch == nil || replay.Mismatch.Path != "receipts[0]" {
		t.Fatalf("replay missed changed receipt policy: %+v, %v", replay, err)
	}
}

func TestReplayRecomputesEvidenceAndSurvivesEdits(t *testing.T) {
	w := workspace(t)
	saved, err := w.Save("", 0, withFault(basic(), CrashAfterCommit, 0))
	if err != nil {
		t.Fatal(err)
	}
	left, err := w.Run(saved.Scenario, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := w.Export(left.ID)
	if err != nil {
		t.Fatal(err)
	}
	edited := saved.Scenario
	edited.Steps[0].Policy = Idempotent
	savedNew, err := w.Save(saved.ID, saved.Revision, edited)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Save(saved.ID, saved.Revision, edited); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale edit was accepted: %v", err)
	}
	reopened, err := Open(w.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	items, err := reopened.Runs()
	if err != nil || len(items) != 1 {
		t.Fatalf("reopened runs %v err %v", items, err)
	}
	newest, err := reopened.Scenario(saved.ID)
	if err != nil || newest.Revision != savedNew.Revision {
		t.Fatalf("reopened scenario %+v err %v", newest, err)
	}
	right, err := reopened.Run(newest.Scenario, newest.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := reopened.Inspect(left.ID)
	if err != nil || !equalJSON(out, left) {
		t.Fatalf("run changed after saving scenario: %+v %v", out, err)
	}
	comparison := Compare(left, right)
	if len(comparison.Settings) != 1 || comparison.Settings[0].Path != "scenario.steps[0].policy" ||
		comparison.FirstTraceDifference == nil || comparison.FirstTraceDifference.Path != "receipts[1]" {
		t.Fatalf("unexpected comparison: %+v", comparison)
	}
	report, err := Replay(pinned)
	if err != nil || !report.Verified {
		t.Fatalf("replay after edit failed: %+v %v", report, err)
	}
	var changed Recording
	if err := Decode(pinned, &changed, MaxRecording); err != nil {
		t.Fatal(err)
	}
	changed.Events[1].Token = "impossible"
	changed.Receipts[0].Payload = json.RawMessage(`-99`)
	tampered, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	report, err = Replay(tampered)
	if err != nil || report.Verified || report.Mismatch == nil || report.Mismatch.Path != "events[1]" {
		t.Fatalf("incorrect divergence: %+v %v", report, err)
	}
	after, err := w.Export(left.ID)
	if err != nil || !bytes.Equal(after, pinned) {
		t.Fatalf("replay changed source: %v", err)
	}
}

func TestConcurrentRunsHaveIndependentStores(t *testing.T) {
	w := workspace(t)
	results := make(chan RunDetail, 4)
	errs := make(chan error, 4)
	var group sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		group.Go(func() {
			got, err := w.Run(basic(), "")
			results <- got
			errs <- err
		})
	}
	group.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]bool{}
	for run := range results {
		if ids[run.ID] || len(run.Recording.Receipts) != 2 || string(run.Recording.Receipts[0].Result) != `{"value":-2}` {
			t.Fatalf("run shared target state: %+v", run)
		}
		ids[run.ID] = true
	}
}
