package lab

import "testing"

func TestReceiptWitnessAndLeaseRules(t *testing.T) {
	s, err := Example()
	if err != nil {
		t.Fatal(err)
	}
	r, err := RunTrial(s)
	if err != nil {
		t.Fatal(err)
	}
	p := DefaultPolicy(s)
	p.Properties = append(p.Properties, Property{ID: "leases", Kind: "fenced-acks", Key: ""}, Property{ID: "done", Kind: "must-complete", Key: ""})
	fs, err := Evaluate(r, p)
	if err != nil {
		t.Fatal(err)
	}
	if fs[0].Status != "violated" || len(fs[0].ReceiptSeqs) != 2 || fs[0].ReceiptSeqs[0] != 1 || fs[0].ReceiptSeqs[1] != 2 {
		t.Fatalf("wrong double commit witness: %+v", fs[0])
	}
	for _, f := range fs[1:] {
		if f.Status != "passed" {
			t.Fatal(f)
		}
	}
	for i := range r.Events {
		if r.Events[i].Kind == "acknowledged" {
			r.Events[i].Receipt = 0
			r.Events[i].Token = "other"
			break
		}
	}
	fs, err = Evaluate(r, p)
	if err != nil || fs[1].Status != "violated" || fs[4].Status != "violated" {
		t.Fatal(err, fs)
	}
	r.Outcome.Status = Incomplete
	fs, err = Evaluate(r, p)
	if err != nil || fs[0].Status != "violated" || fs[len(fs)-1].Status != "inconclusive" {
		t.Fatal(err, fs)
	}
}

func TestPriorReceiptAcrossSteps(t *testing.T) {
	s, _ := Example()
	s.ActiveProfile = ""
	s.Steps[0].Policy = Idempotent
	first := s.Steps[0]
	first.OperationKey = "same"
	second := first
	second.ID = "again"
	s.Steps = []Step{first, second}
	s.Profiles = nil
	r, e := RunTrial(s)
	if e != nil {
		t.Fatal(e)
	}
	fs, e := Evaluate(r, DefaultPolicy(s))
	if e != nil || len(r.Receipts) != 1 || FindingsVerdict(fs) != "passed" {
		t.Fatal(e, fs, r.Receipts)
	}
}
func TestPolicyBounds(t *testing.T) {
	s, _ := Example()
	for _, p := range []Policy{{}, {1, []Property{{ID: "ok", Kind: "ack-has-receipt", Key: "unknown"}}}, {1, []Property{{ID: "ok", Kind: "must-complete", Key: ""}, {ID: "ok", Kind: "fenced-acks", Key: ""}}}, {1, []Property{{ID: "odd/file", Kind: "must-complete", Key: ""}}}} {
		if ValidatePolicy(s, p) == nil {
			t.Fatal(p)
		}
	}
}
