package lab

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
)

func TestQualificationMatrix(t *testing.T) {
	d, err := ExampleSuite()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../examples/qualification.json")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := ParseSuite(raw)
	if err != nil || !equalJSON(d, fixture) {
		t.Fatal("example drift", err)
	}
	q, err := Qualify(t.Context(), d)
	if err != nil || !q.Passed || len(q.Results) != 9 || q.Results[1].Business != "violated" || q.Results[2].Outcome.Status != Failed {
		t.Fatal(q, err)
	}
	again, err := Qualify(t.Context(), fixture)
	if err != nil || !equalJSON(q, again) {
		t.Fatal("qualification drift", err)
	}
	d.Cases[0].Expect.Violations = []string{"once"}
	d.Cases[1].Faults = d.Cases[1].Faults[1:]
	changed, err := Qualify(t.Context(), d)
	if err != nil || changed.ID == q.ID || changed.Passed || changed.Results[1].Passed || len(changed.Results[2].Unobserved) != 1 {
		t.Fatal(changed, err)
	}
	d.Matrix = []Sweep{{Steps: []string{"reserve-stock"}, Attempts: []int{2}, Kinds: []string{DuplicateDelivery}, Expect: Expectation{Workflow: Succeeded}}}
	d.Cases = nil
	q, err = Qualify(t.Context(), d)
	if err != nil || !q.Passed || q.Results[1].Attempts != 3 {
		t.Fatal(q, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Qualify(ctx, d); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	d.Matrix[0].Kinds = make([]string, MaxCases)
	if _, err := Qualify(t.Context(), d); err == nil {
		t.Fatal("oversized matrix")
	}
	for _, raw := range []string{`{"version":1,"version":1}`, `{"name":"missing"}`, `{"matrix":[{"steps":[]} ]}`} {
		if _, err := ParseSuite([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}

// Independent, closed-form oracle for a single logical increment. Each
// lost reply commits a delivery, then consumes a lease. A pre-action
// failure only pays backoff. Normal delivery terminates the prefix.
func TestDeliveryOracle(t *testing.T) {
	for _, policy := range []string{Idempotent, NonIdempotent} {
		for mask := 0; mask < 64; mask++ {
			s := basic()
			s.Steps = s.Steps[:1]
			s.Steps[0].Policy = policy
			s.Steps[0].RetryLimit = 2
			profile := Profile{Name: "oracle"}
			for i := 0; i < 3; i++ {
				k := []string{"", BeforeAction, LostResponse, DuplicateDelivery}[(mask>>(i*2))&3]
				if k != "" {
					profile.Faults = append(profile.Faults, Fault{Step: "stock", Attempt: i + 1, Kind: k, Boundary: boundaries[k]})
				}
			}
			s.Profiles = []Profile{profile}
			s.ActiveProfile = "oracle"
			deliveries, attempts, elapsed, ack := 0, 0, 0, false
			for code := mask; attempts < 3 && !ack; code >>= 2 {
				if attempts > 0 {
					elapsed += 2
				}
				attempts++
				switch code & 3 {
				case 0:
					deliveries++
					elapsed += 5
					ack = true
				case 1:
				case 2:
					deliveries++
					elapsed += 20
				case 3:
					deliveries += 2
					elapsed += 5
					ack = true
				}
			}
			if policy == Idempotent {
				deliveries = min(1, deliveries)
			}
			r, err := RunTrial(s)
			if err != nil {
				t.Fatal(err)
			}
			starts := 0
			for _, e := range r.Events {
				if e.Kind == "attempt_started" {
					starts++
				}
			}
			if len(r.Receipts) != deliveries || r.Outcome.TimeMS != int64(elapsed) || starts != attempts || ack != (r.Outcome.Status == Succeeded) || ack != slices.Contains(kinds(r.Events), "acknowledged") {
				t.Fatalf("mask %d %s expected %d effects %d attempts %d ms ack %v, got %+v", mask, policy, deliveries, attempts, elapsed, ack, r)
			}
		}
	}
}

func TestVerifiedImport(t *testing.T) {
	w := workspace(t)
	raw, err := os.ReadFile("testdata/reservation-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	old, result, err := w.Import(raw)
	if err != nil || !result.Verified || old.Recording.Engine != LegacyEngine {
		t.Fatal(result, err)
	}
	r, err := RunTrial(basic())
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	detail, result, err := w.Import(data)
	if err != nil || !result.Verified || !equalJSON(detail.Recording, r) {
		t.Fatal(result, err)
	}
	r.Events[1].Worker++
	data, _ = json.Marshal(r)
	_, result, err = w.Import(data)
	if err != nil || result.Verified {
		t.Fatal(result, err)
	}
	if runs, err := w.Runs(); err != nil || len(runs) != 2 {
		t.Fatal(runs, err)
	}
}
