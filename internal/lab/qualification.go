package lab

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

const MaxSuite = 256 << 10
const MaxCases = 32

type Suite struct {
	Version  int         `json:"version"`
	Name     string      `json:"name"`
	Baseline Scenario    `json:"baseline"`
	Control  Expectation `json:"control"`
	Cases    []Case      `json:"cases"`
	Matrix   []Sweep     `json:"matrix,omitempty"`
}

type Expectation struct {
	Workflow   string   `json:"workflow"`
	Violations []string `json:"violations,omitempty"`
}

type Case struct {
	Name       string            `json:"name"`
	Faults     []Fault           `json:"faults"`
	Policies   map[string]string `json:"policies,omitempty"`
	Assertions *Policy           `json:"assertions,omitempty"`
	Expect     Expectation       `json:"expect"`
}

type Sweep struct {
	Steps    []string    `json:"steps"`
	Attempts []int       `json:"attempts"`
	Kinds    []string    `json:"kinds"`
	Expect   Expectation `json:"expect"`
}

type Qualification struct {
	Version int          `json:"version"`
	Engine  string       `json:"engine"`
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Results []CaseResult `json:"results"`
	Passed  bool         `json:"passed"`
}

type CaseResult struct {
	Name       string      `json:"name"`
	ID         string      `json:"id"`
	Expect     Expectation `json:"expect"`
	Outcome    Outcome     `json:"outcome"`
	Business   string      `json:"business"`
	Passed     bool        `json:"passed"`
	Faults     []Fault     `json:"faults"`
	Unobserved []Fault     `json:"unobserved"`
	Attempts   int         `json:"attempts"`
	Commits    int         `json:"commits"`
	Findings   []Finding   `json:"findings"`
}

func (d Suite) expand() ([]Case, error) {
	if d.Version != 1 || strings.TrimSpace(d.Name) == "" || len(d.Name) > 100 || d.Baseline.ActiveProfile != "" {
		return nil, fmt.Errorf("use suite version 1, a name of 1..100 bytes and an inactive baseline profile")
	}
	if err := Validate(d.Baseline); err != nil {
		return nil, err
	}
	cases := append([]Case{{Name: "control", Expect: d.Control, Faults: []Fault{}}}, d.Cases...)
	if len(cases) > MaxCases {
		return nil, fmt.Errorf("limit is %d cases including control", MaxCases)
	}
	steps := map[string]Step{}
	for _, step := range d.Baseline.Steps {
		steps[step.ID] = step
	}
	for _, m := range d.Matrix {
		if len(m.Steps) == 0 || len(m.Attempts) == 0 || len(m.Kinds) == 0 {
			return nil, fmt.Errorf("each matrix axis must be nonempty")
		}
		for _, id := range m.Steps {
			st, ok := steps[id]
			if !ok {
				return nil, fmt.Errorf("unknown matrix step %q", id)
			}
			for _, n := range m.Attempts {
				if n < 1 || n > st.RetryLimit+1 {
					return nil, fmt.Errorf("invalid matrix attempt for %s", id)
				}
				for _, kind := range m.Kinds {
					if len(cases) >= MaxCases {
						return nil, fmt.Errorf("matrix exceeds %d cases including control", MaxCases)
					}
					c := Case{Name: fmt.Sprintf("%s/%d/%s", id, n, kind), Expect: m.Expect}
					// Force earlier attempts to fail without ever touching the target.
					for i := 1; i < n; i++ {
						c.Faults = append(c.Faults, Fault{Step: id, Attempt: i, Boundary: boundaries[BeforeAction], Kind: BeforeAction})
					}
					f := Fault{Step: id, Attempt: n, Boundary: boundaries[kind], Kind: kind}
					if kind == LateCompletion {
						f.DelayMS = st.TimeoutMS + st.BackoffMS + 1
					}
					c.Faults = append(c.Faults, f)
					cases = append(cases, c)
				}
			}
		}
	}
	if len(cases) < 2 {
		return nil, fmt.Errorf("add at least one case or matrix")
	}
	names := map[string]bool{}
	for _, c := range cases {
		if strings.TrimSpace(c.Name) == "" || len(c.Name) > 100 || names[c.Name] {
			return nil, fmt.Errorf("empty, oversized or repeated case name %q", c.Name)
		}
		names[c.Name] = true
		if _, err := c.scenario(d.Baseline); err != nil {
			return nil, fmt.Errorf("case %q: %w", c.Name, err)
		}
	}
	return cases, nil
}

func (c Case) scenario(base Scenario) (Scenario, error) {
	s := base
	s.Steps = slices.Clone(base.Steps)
	if c.Name != "control" {
		s.ActiveProfile = c.Name
		s.Profiles = []Profile{{Name: c.Name, Faults: c.Faults}}
	}
	applied := 0
	for i, step := range s.Steps {
		if policy, ok := c.Policies[step.ID]; ok && step.Action != Assert {
			s.Steps[i].Policy = policy
			applied++
		}
	}
	if applied != len(c.Policies) {
		return s, fmt.Errorf("policy overrides require a mutating step")
	}
	if c.Assertions != nil {
		s.Assertions = c.Assertions
	}
	if err := Validate(s); err != nil {
		return s, err
	}
	if c.Expect.Workflow != Succeeded && c.Expect.Workflow != Failed {
		return s, fmt.Errorf("expected workflow must be succeeded or failed")
	}
	ids := map[string]bool{}
	for _, p := range DefaultPolicy(s).Properties {
		ids[p.ID] = true
	}
	for _, id := range c.Expect.Violations {
		if !ids[id] {
			return s, fmt.Errorf("unknown or repeated expected violation %q", id)
		}
		delete(ids, id)
	}
	return s, nil
}

func ParseSuite(raw []byte) (Suite, error) {
	var d Suite
	if err := Decode(raw, &d, MaxSuite); err != nil {
		return d, err
	}
	_, err := d.expand()
	return d, err
}

func Qualify(ctx context.Context, d Suite) (Qualification, error) {
	q := Qualification{Version: 1, Engine: EngineVersion, Name: d.Name}
	cases, err := d.expand()
	if err != nil {
		return q, err
	}
	q.ID, err = digest([]any{q.Engine, d})
	if err != nil {
		return q, err
	}
	q.Passed = true
	for _, c := range cases {
		if err := ctx.Err(); err != nil {
			return Qualification{}, err
		}
		s, err := c.scenario(d.Baseline)
		if err != nil {
			return Qualification{}, err
		}
		r, err := RunTrial(s)
		if err != nil {
			return Qualification{}, err
		}
		result := assessCase(c, r)
		q.Results = append(q.Results, result)
		q.Passed = q.Passed && result.Passed
	}
	return q, nil
}

func assessCase(c Case, r Recording) CaseResult {
	out := CaseResult{Name: c.Name, ID: r.ScenarioDigest, Expect: c.Expect, Outcome: r.Outcome, Business: FindingsVerdict(r.Findings), Findings: r.Findings, Commits: len(r.Receipts), Faults: c.Faults, Unobserved: []Fault{}}
	markers := map[string]string{BeforeAction: "failure_before_action", DuringAttempt: "worker_failed", LostResponse: "response_lost", CrashAfterCommit: "worker_crash", DuplicateDelivery: "duplicate_delivered", LateCompletion: "completion_delayed"}
	for _, e := range r.Events {
		if e.Kind == "attempt_started" {
			out.Attempts++
		}
	}
	for _, f := range c.Faults {
		if !slices.ContainsFunc(r.Events, func(e Event) bool { return e.Step == f.Step && e.Attempt == f.Attempt && e.Kind == markers[f.Kind] }) {
			out.Unobserved = append(out.Unobserved, f)
		}
	}
	out.Passed = len(out.Unobserved) == 0 && r.Outcome.Status == c.Expect.Workflow
	for _, finding := range out.Findings {
		expected := "passed"
		if slices.Contains(c.Expect.Violations, finding.ID) {
			expected = "violated"
		}
		if finding.Status != expected {
			out.Passed = false
		}
	}
	return out
}

func ExampleSuite() (Suite, error) {
	s, err := Example()
	if err != nil {
		return Suite{}, err
	}
	s.ActiveProfile, s.Profiles = "", []Profile{}
	s.Steps[0].Policy = Idempotent
	s.Assertions = &Policy{1, []Property{
		{ID: "quantity", Kind: "counter", Target: "available", Expected: new(int64(-1))},
		{ID: "once", Kind: "at-most-one-commit", Key: "reserve-stock"},
		{ID: "notification", Kind: "record-count", Target: "notifications", Expected: new(int64(1))},
		{ID: "leases", Kind: "fenced-acks"},
	}}
	ok := Expectation{Workflow: Succeeded}
	loss := Fault{Step: "reserve-stock", Attempt: 1, Kind: LostResponse, Boundary: boundaries[LostResponse]}
	return Suite{Version: 1, Name: "Reservation retry", Baseline: s, Control: ok,
		Cases: []Case{
			{Name: "unprotected", Policies: map[string]string{"reserve-stock": NonIdempotent}, Faults: []Fault{loss}, Expect: Expectation{Workflow: Succeeded, Violations: []string{"quantity", "once"}}},
			{Name: "exhaustion", Faults: []Fault{{Step: "reserve-stock", Attempt: 1, Kind: BeforeAction, Boundary: boundaries[BeforeAction]}, {Step: "reserve-stock", Attempt: 2, Kind: DuringAttempt, Boundary: boundaries[DuringAttempt]}}, Assertions: &Policy{1, []Property{{ID: "no-stock", Kind: "forbidden", Key: "reserve-stock"}, {ID: "no-notification", Kind: "forbidden", Key: "record-notification"}, {ID: "limit", Kind: "max-attempts", Step: "reserve-stock", Expected: new(int64(2))}}}, Expect: Expectation{Workflow: Failed}},
		},
		Matrix: []Sweep{{Steps: []string{"reserve-stock"}, Attempts: []int{1}, Kinds: []string{BeforeAction, DuringAttempt, CrashAfterCommit, LostResponse, DuplicateDelivery, LateCompletion}, Expect: ok}}}, nil
}
