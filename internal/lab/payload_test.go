package lab

import (
	"encoding/json"
	"strings"
	"testing"
)

func FuzzResolvedSize(f *testing.F) {
	for _, raw := range []string{`{"x":["<>&",null,1]}`, `[]`, `"\u2028"`, `{"α":"\u0001"}`} {
		f.Add(raw, 15)
	}
	f.Fuzz(func(t *testing.T, raw string, limit int) {
		if len(raw) > 1<<16 || limit < 0 || limit > 1<<16 {
			return
		}
		var v any
		if err := Decode([]byte(raw), &v, MaxScenario); err != nil {
			return
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return
		}
		left := limit
		if got := fitsPayload(v, &left); got != (len(encoded) <= limit) {
			t.Fatalf("fits=%t encoded length=%d budget=%d", got, len(encoded), limit)
		}
	})
}
func TestLargeReferencedPayload(t *testing.T) {
	s, _ := Example()
	s.Input["large"] = strings.Repeat("x", 8000)
	refs := make([]any, 40)
	for i := range refs {
		refs[i] = map[string]any{"$ref": "/input/large"}
	}
	s.Steps[0].Action = Append
	s.Steps[0].Value = refs
	s.ActiveProfile = ""
	r, e := RunTrial(s)
	if e != nil || r.Outcome.Status != Failed || len(r.Receipts) != 0 || r.Outcome.Message != "Resolved value exceeds 8 KiB." {
		t.Fatal(e, r.Outcome)
	}
}
