package lab

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestCampaignReducesSameReceiptViolation(t *testing.T) {
	s := withFault(basic(), DuplicateDelivery, 0)
	s.Profiles[0].Faults = append(s.Profiles[0].Faults, Fault{Step: "log", Attempt: 1, Kind: BeforeAction, Boundary: boundaries[BeforeAction]})
	// Without the stock rule, "complete" still fails. That other property
	// alone must never be accepted as a reproduction of "once-stock".
	p := Policy{1, []Property{{ID: "once-stock", Kind: "at-most-one-commit", Key: "stock"}, {ID: "complete", Kind: "must-complete", Key: ""}}}
	original, _ := json.Marshal(s)
	control := CampaignOptions{Seed: 931, Trials: 2, Shrink: 16}
	run, err := RunCampaign(t.Context(), s, p, control)
	if err != nil || run.Verdict != "violated" || run.TrialsRun != 2 || run.VerificationRuns != 1 || !run.OneMinimal {
		t.Fatal(run, err)
	}
	if run.Trials[0].Source != "control" || run.Trials[0].Verdict != "passed" || run.Trials[1].Source != "active" || run.Trials[1].Outcome.Status != Failed || run.Trials[1].Outcome.Message != "" {
		t.Fatal(run.Trials)
	}
	if len(run.OriginalFaults) != 2 || len(run.MinimizedFaults) != 1 || run.MinimizedFaults[0].Kind != DuplicateDelivery ||
		run.Finding.ID != "once-stock" || run.Finding.Key != "stock" || !slices.Equal(run.Finding.ReceiptSeqs, []int{1, 2}) || run.Recording.Outcome.Status != Succeeded {
		t.Fatal(run)
	}
	replayed, err := json.Marshal(run.Recording)
	if err != nil {
		t.Fatal(err)
	}
	check, err := Replay(replayed)
	if err != nil || !check.Verified {
		t.Fatal(check, err)
	}
	removed, err := RunTrial(withReducedRules(*run.Minimized, []Fault{}))
	if err != nil {
		t.Fatal(err)
	}
	findings, err := Evaluate(removed, p)
	if err != nil || sameViolation(findings, *run.Finding) != nil {
		t.Fatal(findings, err)
	}
	stillOriginal, _ := json.Marshal(s)
	if string(original) != string(stillOriginal) {
		t.Fatal("an exploratory run mutated its input")
	}
	wire, err := json.Marshal(run)
	if err != nil || strings.Contains(string(wire), `"events":`) || strings.Contains(string(wire), `"steps":`) {
		t.Fatal("report unexpectedly includes full artifacts", err)
	}
}

func TestCampaignBoundedRepeatabilityAndScratchIsolation(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	s := withFault(basic(), LostResponse, 0)
	s.Steps[0].Policy = Idempotent
	p := DefaultPolicy(s)
	opts := CampaignOptions{Seed: ^uint64(0), Trials: 7, Shrink: 6}
	first, err := RunCampaign(t.Context(), s, p, opts)
	if err != nil || first.Verdict == "violated" || first.TrialsRun != 7 || first.ShrinkRuns != 0 || first.Minimized != nil || first.Trials[1].Verdict != "passed" {
		t.Fatal(first, err)
	}
	repeat, err := RunCampaign(t.Context(), s, p, opts)
	if err != nil || !equalJSON(first, repeat) {
		t.Fatal("same seed and versions diverged", first, repeat, err)
	}
	different, err := RunCampaign(t.Context(), s, p, CampaignOptions{Seed: 25, Trials: 7, Shrink: 6})
	if err != nil || equalJSON(first.Trials[2:], different.Trials[2:]) {
		t.Fatal("different seeds never changed generated schedules", err)
	}
	files, err := os.ReadDir(tmp)
	if err != nil || len(files) != 0 {
		t.Fatal("trial leaked scratch files", files, err)
	}
	b, err := json.Marshal(first)
	if err != nil || !strings.Contains(string(b), `"seed":"18446744073709551615"`) {
		t.Fatal("seed lost JSON precision", err)
	}
}

func TestCampaignLimitsCancellationAndInconclusive(t *testing.T) {
	s := withFault(basic(), DuplicateDelivery, 0)
	p := DefaultPolicy(s)
	for _, opts := range []CampaignOptions{{Trials: 0}, {Trials: MaxCampaignTrials + 1}, {Trials: 1, Shrink: -1}, {Trials: 1, Shrink: MaxShrinkRuns + 1}} {
		r, err := RunCampaign(t.Context(), s, p, opts)
		if err == nil || r.TrialsRun != 0 {
			t.Fatal("invalid limits accepted", opts, r)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, err := RunCampaign(ctx, s, p, CampaignOptions{Trials: 1})
	if !errors.Is(err, context.Canceled) || r.TrialsRun != 0 {
		t.Fatal(r, err)
	}
	r, err = RunCampaign(t.Context(), s, p, CampaignOptions{Trials: 2, Shrink: 0})
	if err != nil || r.OneMinimal || r.ShrinkRuns != 0 || r.Verdict != "violated" || r.VerificationRuns != 1 {
		t.Fatal(r, err)
	}
	stopped := withFault(basic(), BeforeAction, 0)
	stopped.Steps[0].RetryLimit = 0
	r, err = RunCampaign(t.Context(), stopped, DefaultPolicy(stopped), CampaignOptions{Trials: 2})
	if err != nil || r.Verdict != "inconclusive" || r.Minimized != nil {
		t.Fatal(r, err)
	}
	if r, err = RunCampaign(t.Context(), s, Policy{}, CampaignOptions{Trials: 1}); err == nil || r.TrialsRun != 0 {
		t.Fatal("invalid policy executed")
	}
}

func TestCampaignZeroRuleViolation(t *testing.T) {
	s := basic()
	s.Steps = []Step{{ID: "check", Action: Assert, Value: json.Number("1"), Target: "absent", Policy: Idempotent, TimeoutMS: 2}}
	r, err := RunCampaign(t.Context(), s, DefaultPolicy(s), CampaignOptions{Trials: 3, Shrink: 0})
	if err != nil || r.Verdict != "violated" || r.TrialsRun != 1 || r.ShrinkRuns != 0 || !r.OneMinimal || len(r.MinimizedFaults) != 0 || r.Finding.Kind != "must-complete" {
		t.Fatal(r, err)
	}
}

func TestCampaignGeneratorFixture(t *testing.T) {
	s := basic()
	rng := rand.New(rand.NewPCG(71, 0x77666c61622d7631))
	faults := activeRules(generatedScenario(s, rng))
	want := []Fault{{Step: "stock", Attempt: 1, Boundary: "before_action", Kind: "late_completion", DelayMS: 23}, {Step: "log", Attempt: 1, Boundary: "before_action", Kind: "late_completion", DelayMS: 21}}
	if !slices.Equal(faults, want) {
		t.Fatalf("generator v1 golden got %#v", faults)
	}
}
