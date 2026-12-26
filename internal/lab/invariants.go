package lab

import "fmt"

// Policy names the guarantees an operator expects of one synthetic scenario.
type Policy struct {
	Version    int        `json:"version"`
	Properties []Property `json:"properties"`
}

type Property struct {
	Target       string `json:"target,omitempty"`
	Step         string `json:"step,omitempty"`
	Expected     *int64 `json:"expected,omitempty"`
	AfterReceipt int    `json:"afterReceipt,omitempty"`
	State        string `json:"state,omitempty"`
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Key          string `json:"key,omitempty"`
}

type Finding struct {
	Actual      *int64 `json:"actual,omitempty"`
	Expected    *int64 `json:"expected,omitempty"`
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Key         string `json:"key,omitempty"`
	Status      string `json:"status"`
	EventSeqs   []int  `json:"eventSeqs"`
	ReceiptSeqs []int  `json:"receiptSeqs"`
}

func operationKey(s Step) string {
	if s.OperationKey != "" {
		return s.OperationKey
	}
	return s.ID
}

func DefaultPolicy(s Scenario) Policy {
	if s.Assertions != nil {
		return *s.Assertions
	}
	p := Policy{Version: 1, Properties: []Property{}}
	keys := map[string]bool{}
	for _, step := range s.Steps {
		if step.Action == Assert {
			continue
		}
		k := operationKey(step)
		if keys[k] {
			continue
		}
		keys[k] = true
		p.Properties = append(p.Properties, Property{ID: "once-" + k, Kind: "at-most-one-commit", Key: k}, Property{ID: "ack-" + k, Kind: "ack-has-receipt", Key: k})
	}
	if len(p.Properties) == 0 {
		p.Properties = append(p.Properties, Property{ID: "complete", Kind: "must-complete", Key: ""})
	}
	return p
}

func ValidatePolicy(s Scenario, p Policy) error {
	if p.Version != 1 || len(p.Properties) < 1 || len(p.Properties) > 64 {
		return fmt.Errorf("policy requires version 1 and 1 to 64 properties")
	}
	keys := map[string]bool{}
	for _, step := range s.Steps {
		if step.Action != Assert {
			keys[operationKey(step)] = true
		}
	}
	ids := map[string]bool{}
	for i, v := range p.Properties {
		if len(v.ID) > 64 || len(v.ID) == 0 || ids[v.ID] {
			return fmt.Errorf("invalid or repeated policy ID at index %d", i)
		}
		for j, c := range v.ID {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || j > 0 && (c >= '0' && c <= '9' || c == '-' || c == '_')) {
				return fmt.Errorf("invalid policy ID at index %d", i)
			}
		}
		ids[v.ID] = true
		numeric := v.Kind == "counter" || v.Kind == "record-count" || v.Kind == "max-attempts"
		target := v.Kind == "counter" || v.Kind == "record-count"
		if numeric != (v.Expected != nil) || (!target && (v.Target != "" || v.AfterReceipt != 0)) || (v.Kind != "max-attempts" && v.Step != "") || (v.Kind != "terminal" && v.State != "") {
			return fmt.Errorf("property %s has missing or unrelated parameters", v.ID)
		}
		switch v.Kind {
		case "counter", "record-count":
			action := Increment
			if v.Kind == "record-count" {
				action = Append
			}
			found := false
			for _, st := range s.Steps {
				if st.Target == v.Target && st.Action == action {
					found = true
				}
			}
			if !found || v.Key != "" || v.AfterReceipt < 0 || v.AfterReceipt > 240 || action == Append && *v.Expected < 0 {
				return fmt.Errorf("invalid target, checkpoint or expected value for %s", v.ID)
			}
		case "max-attempts":
			found := false
			for _, st := range s.Steps {
				if st.ID == v.Step {
					found = true
				}
			}
			if !found || v.Key != "" || *v.Expected < 0 || *v.Expected > 5 {
				return fmt.Errorf("property %s requires a step and limit 0..5", v.ID)
			}
		case "terminal":
			if v.Key != "" || v.State != Succeeded && v.State != Failed {
				return fmt.Errorf("property %s requires state succeeded or failed", v.ID)
			}
		case "required", "forbidden", "consistent-key", "at-most-one-commit", "ack-has-receipt":
			if !keys[v.Key] {
				return fmt.Errorf("property %s requires a mutating operation key in this scenario", v.ID)
			}
		case "must-complete", "fenced-acks":
			if v.Key != "" {
				return fmt.Errorf("%s takes no operation key", v.Kind)
			}
		default:
			return fmt.Errorf("unknown property kind at index %d", i)
		}
	}
	return nil
}

// Evaluate inspects a recording already obtained from the scheduler or verified by replay.
// A witness remains conclusive even when subsequent events were interrupted.
func Evaluate(r Recording, p Policy) ([]Finding, error) {
	if err := ValidatePolicy(r.Scenario, p); err != nil {
		return nil, err
	}
	steps := map[string]Step{}
	for _, s := range r.Scenario.Steps {
		steps[s.ID] = s
	}
	receipts := map[int]Receipt{}
	for _, v := range r.Receipts {
		if _, ok := receipts[v.Seq]; ok || v.Seq < 1 {
			return nil, fmt.Errorf("invalid receipt sequence")
		}
		receipts[v.Seq] = v
	}
	terminal := r.Outcome.Status == Succeeded || r.Outcome.Status == Failed
	result := make([]Finding, 0, len(p.Properties))
	for _, v := range p.Properties {
		f := Finding{ID: v.ID, Kind: v.Kind, Key: v.Key, Status: "inconclusive", EventSeqs: []int{}, ReceiptSeqs: []int{}, Expected: v.Expected}
		switch v.Kind {
		case "counter", "record-count", "max-attempts", "terminal", "required", "forbidden", "consistent-key":
			if err := evaluateBusiness(r, steps, v, terminal, &f); err != nil {
				return nil, err
			}
		case "fenced-acks":
			live := map[string]Event{}
			witnessed := false
			for _, e := range r.Events {
				if e.Source != "engine" {
					continue
				}
				start, held := live[e.Step]
				switch e.Kind {
				case "attempt_started":
					if held {
						f.Status = "violated"
						f.EventSeqs = append(f.EventSeqs, start.Seq, e.Seq)
					}
					live[e.Step] = e
				case "acknowledged":
					witnessed = true
					step, known := steps[e.Step]
					if !held || !known || e.Token == "" || e.Token != start.Token || e.Attempt != start.Attempt || e.Worker != start.Worker || e.TimeMS < start.TimeMS || e.TimeMS-start.TimeMS >= step.TimeoutMS {
						f.Status = "violated"
						if held {
							f.EventSeqs = append(f.EventSeqs, start.Seq)
						}
						f.EventSeqs = append(f.EventSeqs, e.Seq)
					}
					delete(live, e.Step)
				case "attempt_aborted", "lease_timeout":
					if held && start.Token == e.Token && start.Attempt == e.Attempt {
						delete(live, e.Step)
					}
				}
			}
			if terminal && witnessed && f.Status != "violated" {
				f.Status = "passed"
			}
		case "must-complete":
			if terminal {
				if r.Outcome.Status == Succeeded {
					f.Status = "passed"
				} else {
					f.Status = "violated"
				}
			}
			for _, e := range r.Events {
				if e.Kind == "run_succeeded" || e.Kind == "run_failed" {
					f.EventSeqs = append(f.EventSeqs, e.Seq)
				}
			}
		case "at-most-one-commit":
			for _, rc := range r.Receipts {
				if rc.Key == v.Key {
					f.ReceiptSeqs = append(f.ReceiptSeqs, rc.Seq)
				}
			}
			if len(f.ReceiptSeqs) > 1 {
				f.Status = "violated"
			} else if terminal && len(f.ReceiptSeqs) == 1 {
				f.Status = "passed"
			}
			for _, e := range r.Events {
				if rc, ok := receipts[e.Receipt]; ok && rc.Key == v.Key {
					f.EventSeqs = append(f.EventSeqs, e.Seq)
				}
			}
		case "ack-has-receipt":
			seen := map[int]bool{}
			for _, e := range r.Events {
				s, ok := steps[e.Step]
				if !ok || s.Action == Assert || operationKey(s) != v.Key || e.Kind != "acknowledged" {
					continue
				}
				f.EventSeqs = append(f.EventSeqs, e.Seq)
				rc, ok := receipts[e.Receipt]
				if ok && !seen[rc.Seq] {
					f.ReceiptSeqs = append(f.ReceiptSeqs, rc.Seq)
					seen[rc.Seq] = true
				}
				if !ok || rc.Key != v.Key || rc.Action != s.Action || rc.Target != s.Target || rc.TimeMS > e.TimeMS {
					f.Status = "violated"
				}
			}
			if terminal && len(f.EventSeqs) > 0 && f.Status != "violated" {
				f.Status = "passed"
			}
		}
		result = append(result, f)
	}
	return result, nil
}

func FindingsVerdict(fs []Finding) string {
	if len(fs) == 0 {
		return "inconclusive"
	}
	v := "passed"
	for _, f := range fs {
		if f.Status == "violated" {
			return f.Status
		}
		if f.Status != "passed" {
			v = "inconclusive"
		}
	}
	return v
}

// Checkpoints use the target's commit sequence, independent of whether
// the engine learned about the commit or later accepted the result.
func evaluateBusiness(r Recording, steps map[string]Step, v Property, terminal bool, f *Finding) error {
	decide := func(ok bool) {
		if ok {
			f.Status = "passed"
		} else {
			f.Status = "violated"
		}
	}
	var n int64
	switch v.Kind {
	case "terminal":
		if terminal {
			decide(r.Outcome.Status == v.State)
			if len(r.Events) > 0 {
				f.EventSeqs = append(f.EventSeqs, r.Events[len(r.Events)-1].Seq)
			}
		}
	case "max-attempts":
		for _, e := range r.Events {
			if e.Kind == "attempt_started" && e.Step == v.Step {
				n++
				f.EventSeqs = append(f.EventSeqs, e.Seq)
			}
		}
		f.Actual = &n
		if terminal || n > *v.Expected {
			decide(n <= *v.Expected)
		}
	case "counter", "record-count":
		if v.AfterReceipt > len(r.Receipts) {
			return nil
		}
		for _, rc := range r.Receipts {
			if v.AfterReceipt > 0 && rc.Seq > v.AfterReceipt {
				break
			}
			if rc.Target != v.Target {
				continue
			}
			if rc.Action == Append && v.Kind == "record-count" {
				n++
			} else if rc.Action == Increment && v.Kind == "counter" {
				var result struct {
					Value int64 `json:"value"`
				}
				if err := Decode(rc.Result, &result, maxPayload); err != nil {
					return err
				}
				n = result.Value
			} else {
				continue
			}
			f.ReceiptSeqs = append(f.ReceiptSeqs, rc.Seq)
		}
		f.Actual = &n
		if terminal || v.AfterReceipt > 0 {
			decide(n == *v.Expected)
		}
	case "required", "forbidden", "consistent-key":
		var first Receipt
		conflict := false
		for _, rc := range r.Receipts {
			if rc.Key != v.Key {
				continue
			}
			if first.Seq == 0 {
				first = rc
			}
			if rc.Action != first.Action || rc.Target != first.Target || rc.Policy != first.Policy || !equalJSON(rc.Payload, first.Payload) {
				conflict = true
			}
			f.ReceiptSeqs = append(f.ReceiptSeqs, rc.Seq)
		}
		seen := first.Seq != 0
		if v.Kind == "consistent-key" {
			for _, e := range r.Events {
				st, ok := steps[e.Step]
				if ok && operationKey(st) == v.Key && e.Kind == "action_rejected" && e.Message == keyConflict {
					conflict = true
					f.EventSeqs = append(f.EventSeqs, e.Seq)
				}
			}
			if conflict || terminal && seen {
				decide(!conflict)
			}
		} else if terminal || seen {
			decide(seen == (v.Kind == "required"))
		}
	}
	return nil
}
