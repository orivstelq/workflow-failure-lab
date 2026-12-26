// Build an allowlisted static project with synthetic, replay-verified fixtures.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/orivstelq/workflow-failure-lab/internal/lab"
)

type variant struct {
	Left  lab.Recording   `json:"left"`
	Right lab.Recording   `json:"right"`
	Diff  *lab.Difference `json:"difference"`
}

func main() {
	if err := build(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build() error {
	const dest = "dist/pages/workflow-failure-lab"
	if err := os.MkdirAll(filepath.Join(dest, "demo"), 0755); err != nil {
		return err
	}
	suite, err := lab.ExampleSuite()
	if err != nil {
		return err
	}
	q, err := lab.Qualify(context.Background(), suite)
	if err != nil {
		return err
	}
	if !q.Passed {
		return fmt.Errorf("example qualification failed")
	}
	data := map[string]variant{}
	for _, c := range q.Results {
		if c.Name != "control" && len(c.Faults) != 1 || c.Name == "unprotected" {
			continue
		}
		key := "control"
		if len(c.Faults) > 0 {
			key = c.Faults[0].Kind
		}
		run := func(policy string) (lab.Recording, error) {
			s := suite.Baseline
			s.Steps = slices.Clone(s.Steps)
			s.Steps[0].Policy = policy
			if key != "control" {
				s.ActiveProfile = key
				s.Profiles = []lab.Profile{{Name: key, Faults: c.Faults}}
			}
			r, err := lab.RunTrial(s)
			if err != nil {
				return r, err
			}
			raw, err := json.Marshal(r)
			if err != nil {
				return r, err
			}
			result, err := lab.Replay(raw)
			if err != nil {
				return r, err
			}
			if !result.Verified {
				return r, fmt.Errorf("divergent demo fixture %s", key)
			}
			return r, nil
		}
		a, err := run(lab.NonIdempotent)
		if err != nil {
			return err
		}
		b, err := run(lab.Idempotent)
		if err != nil {
			return err
		}
		// Runs must not share the step slice after the second policy edit.
		if a.Scenario.Steps[0].Policy == b.Scenario.Steps[0].Policy {
			return fmt.Errorf("aliased policies")
		}
		data[key] = variant{a, b, lab.CompareRecordings(a, b).FirstTraceDifference}
	}
	if len(data) != 7 {
		return fmt.Errorf("expected seven paired demo scenarios")
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dest, "demo/recordings.json"), raw, 0644); err != nil {
		return err
	}
	for _, f := range []string{"site/index.html", "site/public.css", "site/demo/index.html", "site/demo/demo.js", "internal/web/assets/evidence.js", "internal/web/assets/style.css", "docs/inspector.png"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		out := filepath.Base(f)
		if filepath.Dir(f) == "site/demo" {
			out = "demo/" + out
		}
		if err := os.WriteFile(filepath.Join(dest, out), raw, 0644); err != nil {
			return err
		}
	}
	return nil
}
