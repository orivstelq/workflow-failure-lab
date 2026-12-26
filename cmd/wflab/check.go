package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/orivstelq/workflow-failure-lab/internal/lab"
)

func checkCommand(name string, args []string) error {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	policyPath := f.String("policy", "", "property policy")
	var rec bool
	var dir string
	var opts lab.CampaignOptions
	if name == "check" {
		f.BoolVar(&rec, "recording", false, "verify a portable recording before checking")
	} else {
		f.Uint64Var(&opts.Seed, "seed", 1, "generator seed")
		f.IntVar(&opts.Trials, "trials", 12, "trial budget")
		f.IntVar(&opts.Shrink, "shrink", 16, "reduction budget")
		f.StringVar(&dir, "output", "", "new private evidence directory")
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(usage)
			return nil
		}
		return usageError(err.Error())
	}
	if f.NArg() != 1 || f.Arg(0) == "-" && *policyPath == "-" {
		return usageError("provide one input; only one document can use stdin")
	}
	var r lab.Recording
	var s lab.Scenario
	var err error
	if rec {
		raw, e := load(f.Arg(0), lab.MaxRecording)
		if e != nil {
			return e
		}
		replay, e := lab.Replay(raw)
		if e != nil {
			if errors.Is(e, lab.ErrInvalidRecording) || errors.Is(e, lab.ErrIncomplete) {
				return usageError(e.Error())
			}
			return e
		}
		if !replay.Verified {
			return commandError{4, "recording did not match replay; properties were not evaluated"}
		}
		if err = lab.Decode(raw, &r, lab.MaxRecording); err != nil {
			return err
		}
		s = r.Scenario
	} else {
		s, err = loadScenario(f.Arg(0))
		if err != nil {
			return err
		}
	}
	p := lab.DefaultPolicy(s)
	if *policyPath != "" {
		raw, e := load(*policyPath, lab.MaxScenario)
		if e != nil {
			return e
		}
		p = lab.Policy{}
		if e = lab.Decode(raw, &p, lab.MaxScenario); e != nil {
			return usageError(e.Error())
		}
	}
	if err = lab.ValidatePolicy(s, p); err != nil {
		return usageError(err.Error())
	}
	if name == "check" {
		if !rec {
			r, err = lab.RunTrial(s)
			if err != nil {
				return err
			}
		}
		findings, e := lab.Evaluate(r, p)
		if e != nil {
			return e
		}
		v := lab.FindingsVerdict(findings)
		if e = output(map[string]any{"version": 1, "outcome": r.Outcome.Status, "verdict": v, "findings": findings}); e != nil {
			return e
		}
		return verdictExit(v)
	}
	if opts.Trials < 1 || opts.Trials > 32 || opts.Shrink < 0 || opts.Shrink > 64 {
		return usageError("trials must be 1..32 and shrink 0..64")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	result, e := lab.RunCampaign(ctx, s, p, opts)
	if e != nil {
		return e
	}
	if dir != "" {
		if e = writeBundle(dir, s, p, result); e != nil {
			return e
		}
	}
	if e = output(result); e != nil {
		return e
	}
	return verdictExit(result.Verdict)
}

func verdictExit(v string) error {
	switch v {
	case "passed":
		return nil
	case "violated":
		return commandError{5, "a checked property was violated"}
	case "inconclusive":
		return commandError{6, "insufficient observations for all checked properties"}
	}
	return fmt.Errorf("unexpected verdict")
}

// The manifest is written last. Existing paths are never adopted.
func writeBundle(dir string, s lab.Scenario, p lab.Policy, r lab.CampaignResult) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	manifest := map[string]string{}
	write := func(name string, v any) error {
		b, e := json.Marshal(v)
		if e != nil {
			return e
		}
		fd, e := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = fd.Write(b)
		if e == nil {
			e = fd.Sync()
		}
		cl := fd.Close()
		if e == nil {
			e = cl
		}
		if e == nil {
			manifest[name] = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		return e
	}
	files := []struct {
		name string
		v    any
	}{{"input.json", s}, {"policy.json", p}, {"report.json", r}}
	if r.Minimized != nil {
		files = append(files, struct {
			name string
			v    any
		}{"minimized.json", r.Minimized}, struct {
			name string
			v    any
		}{"recording.json", r.Recording})
	}
	for _, file := range files {
		if err := write(file.name, file.v); err != nil {
			return err
		}
	}
	return write("manifest.json", manifest)
}

func qualify(d lab.Suite, human bool) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	report, err := lab.Qualify(ctx, d)
	if err != nil {
		return err
	}
	if human {
		fmt.Printf("%q  %s\n", report.Name, report.ID)
		for _, r := range report.Results {
			verdict := "FAIL"
			if r.Passed {
				verdict = "PASS"
			}
			fmt.Printf("%s  %q  workflow %s  business %s  %d virtual ms  %d attempts  %d commits\n", verdict, r.Name, r.Outcome.Status, r.Business, r.Outcome.TimeMS, r.Attempts, r.Commits)
			for _, f := range r.Findings {
				if f.Status != "passed" {
					fmt.Printf("      %s %s  receipts %v  events %v\n", f.ID, f.Status, f.ReceiptSeqs, f.EventSeqs)
				}
			}
			for _, f := range r.Unobserved {
				fmt.Printf("      fault not observed on %s attempt %d (%s)\n", f.Step, f.Attempt, f.Kind)
			}
		}
	} else if err := output(report); err != nil {
		return err
	}
	if !report.Passed {
		return commandError{5, "qualification expectations were not met"}
	}
	return nil
}
