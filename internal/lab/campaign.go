package lab

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"time"
)

const (
	CampaignGenerator = "wflab-faults-v1"
	MaxCampaignTrials = 32
	MaxShrinkRuns     = 64
)

type CampaignOptions struct {
	Seed           uint64
	Trials, Shrink int
}

type CampaignTrial struct {
	Index   int     `json:"index"`
	Source  string  `json:"source"`
	Faults  []Fault `json:"faults"`
	Outcome Outcome `json:"outcome"`
	Verdict string  `json:"verdict"`
}

type CampaignResult struct {
	Generator        string          `json:"generator"`
	Engine           string          `json:"engine"`
	Seed             uint64          `json:"seed,string"`
	TrialLimit       int             `json:"trialLimit"`
	ShrinkLimit      int             `json:"shrinkLimit"`
	TrialsRun        int             `json:"trialsRun"`
	ShrinkRuns       int             `json:"shrinkRuns"`
	VerificationRuns int             `json:"verificationRuns"`
	Trials           []CampaignTrial `json:"trials"`
	Verdict          string          `json:"verdict"`
	OriginalFinding  *Finding        `json:"originalFinding,omitempty"`
	Finding          *Finding        `json:"finding,omitempty"`
	OriginalFaults   []Fault         `json:"originalFaults"`
	MinimizedFaults  []Fault         `json:"minimizedFaults"`
	OneMinimal       bool            `json:"oneMinimal"`
	Minimized        *Scenario       `json:"-"`
	Recording        *Recording      `json:"-"`
}

// RunTrial runs exactly one validated local scenario. Scratch databases are
// independent of any user workspace; only the recording escapes the trial.
func RunTrial(s Scenario) (Recording, error) {
	if err := Validate(s); err != nil {
		return Recording{}, err
	}
	dir, err := os.MkdirTemp("", "wflab-trial-")
	if err != nil {
		return Recording{}, err
	}
	defer os.RemoveAll(dir)
	stores, err := openRun(dir, "rwc")
	if err != nil {
		return Recording{}, err
	}
	defer stores.close()
	if err := stores.start("", "", s, time.Unix(0, 0).UTC()); err != nil {
		return Recording{}, err
	}
	return execute(stores, s)
}

func activeRules(s Scenario) []Fault {
	for _, profile := range s.Profiles {
		if profile.Name == s.ActiveProfile {
			return slices.Clone(profile.Faults)
		}
	}
	return []Fault{}
}

func generatedScenario(s Scenario, rng *rand.Rand) Scenario {
	// Every pair has at most one rule. Enumerate by step index and then
	// attempt, independent of the order of fields or any Go map.
	type pair struct {
		step    int
		attempt int
	}
	var pairs []pair
	for i, step := range s.Steps {
		for j := 1; j <= step.RetryLimit+1; j++ {
			pairs = append(pairs, pair{i, j})
		}
	}
	count := 1 + rng.IntN(min(4, len(pairs)))
	rng.Shuffle(len(pairs), func(i, j int) { pairs[i], pairs[j] = pairs[j], pairs[i] })
	var rules []Fault
	for _, p := range pairs[:count] {
		step := s.Steps[p.step]
		kinds := []string{BeforeAction, DuplicateDelivery, LateCompletion}
		if step.Action != Assert {
			kinds = append(kinds, CrashAfterCommit, LostResponse)
		}
		kind := kinds[rng.IntN(len(kinds))]
		f := Fault{Step: step.ID, Attempt: p.attempt, Kind: kind, Boundary: boundaries[kind]}
		if kind == LateCompletion {
			f.DelayMS = step.TimeoutMS + step.BackoffMS + 1
		}
		rules = append(rules, f)
	}
	// Other named profiles cannot affect this generated execution. Near the
	// scenario byte limit, retain the longest valid prefix of this schedule.
	base := s
	base.ActiveProfile = "generated"
	for len(rules) > 0 {
		base.Profiles = []Profile{{Name: "generated", Faults: rules}}
		if Validate(base) == nil {
			return base
		}
		rules = rules[:len(rules)-1]
	}
	s.ActiveProfile = ""
	return s
}

func withReducedRules(s Scenario, rules []Fault) Scenario {
	s.Profiles = slices.Clone(s.Profiles)
	for i, p := range s.Profiles {
		if p.Name == s.ActiveProfile {
			s.Profiles[i].Faults = rules
			break
		}
	}
	return s
}

func assessedTrial(ctx context.Context, s Scenario, p Policy) (Recording, []Finding, error) {
	if err := ctx.Err(); err != nil {
		return Recording{}, nil, err
	}
	r, err := RunTrial(s)
	if err != nil {
		return Recording{}, nil, err
	}
	if err := ctx.Err(); err != nil {
		return Recording{}, nil, err
	}
	findings, err := Evaluate(r, p)
	return r, findings, err
}

func sameViolation(findings []Finding, target Finding) *Finding {
	for i, f := range findings {
		if f.Status == "violated" && f.ID == target.ID && f.Kind == target.Kind && f.Key == target.Key {
			return &findings[i]
		}
	}
	return nil
}

// RunCampaign executes the control, the selected profile and seeded schedules
// until a property violation or the trial bound. Each retained reduction was
// independently executed with the same invariant and logical subject.
func RunCampaign(ctx context.Context, s Scenario, p Policy, opts CampaignOptions) (CampaignResult, error) {
	out := CampaignResult{Generator: CampaignGenerator, Engine: EngineVersion, Seed: opts.Seed, TrialLimit: opts.Trials, ShrinkLimit: opts.Shrink, Verdict: "inconclusive", Trials: []CampaignTrial{}}
	if opts.Trials < 1 || opts.Trials > MaxCampaignTrials || opts.Shrink < 0 || opts.Shrink > MaxShrinkRuns {
		return out, fmt.Errorf("campaign requires 1..%d trials and 0..%d shrink runs", MaxCampaignTrials, MaxShrinkRuns)
	}
	if err := Validate(s); err != nil {
		return out, err
	}
	if err := ValidatePolicy(s, p); err != nil {
		return out, err
	}
	// The stream identifier is fixed for this generator version.
	rng := rand.New(rand.NewPCG(opts.Seed, 0x77666c61622d7631))
	inconclusive := false
	for i := 0; i < opts.Trials; i++ {
		scenario, source := s, "active"
		switch {
		case i == 0:
			scenario.ActiveProfile = ""
			source = "control"
		case i == 1 && s.ActiveProfile != "":
		default:
			scenario = generatedScenario(s, rng)
			source = "generated"
		}
		r, findings, err := assessedTrial(ctx, scenario, p)
		if err != nil {
			return out, err
		}
		verdict := FindingsVerdict(findings)
		rules := activeRules(scenario)
		out.Trials = append(out.Trials, CampaignTrial{Index: i + 1, Source: source, Faults: rules, Outcome: Outcome{Status: r.Outcome.Status, TimeMS: r.Outcome.TimeMS}, Verdict: verdict})
		out.TrialsRun++
		if verdict == "violated" {
			index := slices.IndexFunc(findings, func(f Finding) bool { return f.Status == "violated" })
			witness := &findings[index]
			out.OriginalFinding = witness
			out.OriginalFaults = slices.Clone(rules)
			return reduceWitness(ctx, r, p, *witness, &out)
		}
		inconclusive = inconclusive || verdict == "inconclusive"
	}
	if !inconclusive {
		out.Verdict = "passed"
	}
	return out, nil
}

func reduceWitness(ctx context.Context, original Recording, p Policy, target Finding, out *CampaignResult) (CampaignResult, error) {
	best := original
	rules := activeRules(best.Scenario)
	// Retest every position after a successful deletion. This is necessary
	// when fault interactions are nonmonotonic.
	width := max(1, (len(rules)+1)/2)
search:
	for len(rules) > 0 {
		for start := 0; start < len(rules); {
			if out.ShrinkRuns == out.ShrinkLimit {
				break search
			}
			end := min(start+width, len(rules))
			candidate := append([]Fault{}, rules[:start]...)
			candidate = append(candidate, rules[end:]...)
			sc := withReducedRules(original.Scenario, candidate)
			observed, findings, err := assessedTrial(ctx, sc, p)
			if err != nil {
				return *out, err
			}
			out.ShrinkRuns++
			if sameViolation(findings, target) != nil {
				best, rules = observed, candidate
				start = 0
			} else {
				start = end
			}
		}
		if width == 1 {
			out.OneMinimal = true
			break
		}
		width = (width + 1) / 2
	}
	if len(rules) == 0 {
		out.OneMinimal = true
	}
	verified, findings, err := assessedTrial(ctx, best.Scenario, p)
	if err != nil {
		return *out, err
	}
	out.VerificationRuns++
	witness := sameViolation(findings, target)
	if witness == nil || !equalJSON(best, verified) {
		return *out, fmt.Errorf("reduced recording did not reproduce the selected violation")
	}
	out.Verdict = "violated"
	out.Finding = witness
	out.Minimized = &verified.Scenario
	out.Recording = &verified
	out.MinimizedFaults = rules
	return *out, nil
}
