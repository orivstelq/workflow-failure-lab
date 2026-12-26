package lab

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"
)

const (
	Running    = "running"
	Succeeded  = "succeeded"
	Failed     = "failed"
	Incomplete = "incomplete"
)

type Event struct {
	Seq     int    `json:"seq"`
	TimeMS  int64  `json:"timeMs"`
	Source  string `json:"source"`
	Kind    string `json:"kind"`
	Step    string `json:"step,omitempty"`
	Attempt int    `json:"attempt,omitempty"`
	Token   string `json:"token,omitempty"`
	Worker  int    `json:"worker,omitempty"`
	Receipt int    `json:"receipt,omitempty"`
	Message string `json:"message,omitempty"`
}

type Receipt struct {
	Seq     int             `json:"seq"`
	TimeMS  int64           `json:"timeMs"`
	Step    string          `json:"step"`
	Attempt int             `json:"attempt"`
	Token   string          `json:"token"`
	Key     string          `json:"key"`
	Action  string          `json:"action"`
	Target  string          `json:"target"`
	Policy  string          `json:"policy"`
	Payload json.RawMessage `json:"payload"`
	Result  json.RawMessage `json:"result"`
}

type Outcome struct {
	Status  string `json:"status"`
	TimeMS  int64  `json:"timeMs"`
	Message string `json:"message,omitempty"`
}

type Recording struct {
	ScenarioDigest string    `json:"scenarioDigest,omitempty"`
	Findings       []Finding `json:"findings,omitempty"`
	Version        int       `json:"version"`
	Engine         string    `json:"engine"`
	Scenario       Scenario  `json:"scenario"`
	Outcome        Outcome   `json:"outcome"`
	Events         []Event   `json:"events"`
	Receipts       []Receipt `json:"receipts"`
}

const (
	LegacyEngine     = "wflab-scheduler-v1"
	EngineVersion    = "wflab-scheduler-v2"
	RecordingVersion = 2
)

func digest(value any) (string, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func (r *Recording) seal() error {
	if r.Engine == LegacyEngine {
		r.Version = 1
		return nil
	}
	var err error
	r.ScenarioDigest, err = digest(r.Scenario)
	if err != nil {
		return err
	}
	r.Findings, err = Evaluate(*r, DefaultPolicy(r.Scenario))
	return err
}

// ParseRecording validates the format and pinned scenario. Only Replay checks
// whether executing that scenario produces the recorded evidence.
func ParseRecording(raw []byte) (Recording, error) {
	var recorded Recording
	if err := Decode(raw, &recorded, MaxRecording); err != nil {
		return Recording{}, fmt.Errorf("%w: %v", ErrInvalidRecording, err)
	}
	legacy := recorded.Version == 1 && recorded.Engine == LegacyEngine
	if !legacy && (recorded.Version != RecordingVersion || recorded.Engine != EngineVersion) {
		return Recording{}, fmt.Errorf("%w: unsupported recording version or engine", ErrInvalidRecording)
	}
	if recorded.Outcome.Status != Succeeded && recorded.Outcome.Status != Failed {
		return Recording{}, ErrIncomplete
	}
	if err := Validate(recorded.Scenario); err != nil {
		return Recording{}, err
	}
	if len(recorded.Events) > 4096 || len(recorded.Receipts) > 240 || len(recorded.Findings) > 64 {
		return Recording{}, fmt.Errorf("%w: evidence limit exceeded", ErrInvalidRecording)
	}
	if legacy {
		if recorded.Scenario.Assertions != nil || recorded.Findings != nil || recorded.ScenarioDigest != "" {
			return Recording{}, fmt.Errorf("%w: v2 fields in legacy recording", ErrInvalidRecording)
		}
		for _, p := range recorded.Scenario.Profiles {
			for _, f := range p.Faults {
				if f.Kind == DuringAttempt {
					return Recording{}, fmt.Errorf("%w: unknown legacy fault", ErrInvalidRecording)
				}
			}
		}
	} else if len(recorded.ScenarioDigest) != 64 || len(recorded.Findings) == 0 {
		return Recording{}, fmt.Errorf("%w: missing scenario digest or findings", ErrInvalidRecording)
	}
	return recorded, nil
}

type RunSummary struct {
	ID         string     `json:"id"`
	ScenarioID string     `json:"scenarioId,omitempty"`
	Name       string     `json:"name"`
	Started    time.Time  `json:"started"`
	Finished   *time.Time `json:"finished,omitempty"`
	Outcome    Outcome    `json:"outcome"`
	Attempts   int        `json:"attempts"`
}

type RunDetail struct {
	RunSummary
	Recording Recording `json:"recording"`
}

type SavedScenario struct {
	ID       string    `json:"id"`
	Revision int       `json:"revision"`
	Updated  time.Time `json:"updated"`
	Scenario Scenario  `json:"scenario"`
}

type Difference struct {
	Path  string `json:"path"`
	Left  any    `json:"left"`
	Right any    `json:"right"`
}

type StepAttempts struct {
	Step  string `json:"step"`
	Left  int    `json:"left"`
	Right int    `json:"right"`
}

type Comparison struct {
	Left  RunSummary `json:"left"`
	Right RunSummary `json:"right"`
	EvidenceComparison
}

type RecordingComparison struct {
	LeftOutcome  Outcome `json:"leftOutcome"`
	RightOutcome Outcome `json:"rightOutcome"`
	EvidenceComparison
}

type EvidenceComparison struct {
	LeftBusiness         string         `json:"leftBusiness"`
	RightBusiness        string         `json:"rightBusiness"`
	LeftEngine           string         `json:"leftEngine"`
	RightEngine          string         `json:"rightEngine"`
	Settings             []Difference   `json:"settings"`
	Attempts             []StepAttempts `json:"attempts"`
	LeftReceipts         []Receipt      `json:"leftReceipts"`
	RightReceipts        []Receipt      `json:"rightReceipts"`
	FirstTraceDifference *Difference    `json:"firstTraceDifference"`
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func equalJSON(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Equal(left, right)
}

func Compare(left, right RunDetail) Comparison {
	return Comparison{
		Left: left.RunSummary, Right: right.RunSummary,
		EvidenceComparison: compareEvidence(left.Recording, right.Recording),
	}
}

func CompareRecordings(left, right Recording) RecordingComparison {
	return RecordingComparison{
		LeftOutcome: left.Outcome, RightOutcome: right.Outcome,
		EvidenceComparison: compareEvidence(left, right),
	}
}

func compareEvidence(l, r Recording) EvidenceComparison {
	verdict := func(r Recording) string {
		fs, err := Evaluate(r, DefaultPolicy(r.Scenario))
		if err != nil {
			return "inconclusive"
		}
		return FindingsVerdict(fs)
	}
	c := EvidenceComparison{
		LeftBusiness: verdict(l), RightBusiness: verdict(r), LeftEngine: l.Engine, RightEngine: r.Engine,
		Settings: []Difference{}, Attempts: []StepAttempts{},
		LeftReceipts: l.Receipts, RightReceipts: r.Receipts,
		FirstTraceDifference: firstEvidenceDifference(l, r, false),
	}
	diffSettings("scenario", jsonTree(l.Scenario), jsonTree(r.Scenario), &c.Settings)
	attempts := map[string]StepAttempts{}
	for _, s := range append(slices.Clone(l.Scenario.Steps), r.Scenario.Steps...) {
		attempts[s.ID] = StepAttempts{Step: s.ID}
	}
	for _, event := range l.Events {
		if event.Kind == "attempt_started" {
			count := attempts[event.Step]
			count.Left++
			attempts[event.Step] = count
		}
	}
	for _, event := range r.Events {
		if event.Kind == "attempt_started" {
			count := attempts[event.Step]
			count.Right++
			attempts[event.Step] = count
		}
	}
	for _, id := range sortedKeys(attempts) {
		c.Attempts = append(c.Attempts, attempts[id])
	}
	return c
}

func jsonTree(value any) any {
	b, _ := json.Marshal(value)
	var out any
	_ = Decode(b, &out, MaxRecording)
	return out
}

func diffSettings(path string, left, right any, changes *[]Difference) {
	if equalJSON(left, right) {
		return
	}
	lm, lok := left.(map[string]any)
	rm, rok := right.(map[string]any)
	if lok && rok {
		keys := maps.Clone(lm)
		maps.Copy(keys, rm)
		for _, k := range sortedKeys(keys) {
			lv, le := lm[k]
			rv, re := rm[k]
			field := path + "." + k
			if le != re && lv == nil && rv == nil {
				*changes = append(*changes, Difference{field, lv, rv})
				continue
			}
			diffSettings(field, lv, rv, changes)
		}
		return
	}
	ls, lok := left.([]any)
	rs, rok := right.([]any)
	if lok && rok {
		for i := 0; i < max(len(ls), len(rs)); i++ {
			var lv, rv any
			if i < len(ls) {
				lv = ls[i]
			}
			if i < len(rs) {
				rv = rs[i]
			}
			field := fmt.Sprintf("%s[%d]", path, i)
			if i >= len(ls) || i >= len(rs) {
				*changes = append(*changes, Difference{field, lv, rv})
				continue
			}
			diffSettings(field, lv, rv, changes)
		}
		return
	}
	*changes = append(*changes, Difference{path, left, right})
}

func sortRuns(out []RunSummary) {
	slices.SortFunc(out, func(a, b RunSummary) int {
		if order := b.Started.Compare(a.Started); order != 0 {
			return order
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
}
