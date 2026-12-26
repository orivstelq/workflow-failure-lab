package lab

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

const (
	SchemaVersion = 1
	MaxScenario   = 64 << 10
	MaxRecording  = 16 << 20
	maxPayload    = 8 << 10
)

const (
	Append        = "append"
	Increment     = "increment"
	Assert        = "assert"
	Idempotent    = "idempotent"
	NonIdempotent = "non-idempotent"
)

var identifier = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,39}$")

type Scenario struct {
	Assertions    *Policy        `json:"assertions,omitempty"`
	Version       int            `json:"version"`
	Name          string         `json:"name"`
	Input         map[string]any `json:"input"`
	Workers       int            `json:"workers"`
	Steps         []Step         `json:"steps"`
	Profiles      []Profile      `json:"profiles"`
	ActiveProfile string         `json:"activeProfile"`
}

type Step struct {
	ID           string `json:"id"`
	Action       string `json:"action"`
	Target       string `json:"target"`
	Value        any    `json:"value"`
	OperationKey string `json:"operationKey,omitempty"`
	Policy       string `json:"policy"`
	DurationMS   int64  `json:"durationMs"`
	TimeoutMS    int64  `json:"timeoutMs"`
	RetryLimit   int    `json:"retryLimit"`
	BackoffMS    int64  `json:"backoffMs"`
}

type Profile struct {
	Name   string  `json:"name"`
	Faults []Fault `json:"faults"`
}

type Fault struct {
	Step     string `json:"step"`
	Attempt  int    `json:"attempt"`
	Boundary string `json:"boundary"`
	Kind     string `json:"kind"`
	DelayMS  int64  `json:"delayMs,omitempty"`
}

const (
	DuringAttempt     = "during_attempt"
	BeforeAction      = "before_action"
	CrashAfterCommit  = "crash_after_commit"
	LostResponse      = "lost_response"
	DuplicateDelivery = "duplicate_delivery"
	LateCompletion    = "late_completion"
)

var boundaries = map[string]string{
	DuringAttempt:     "attempt",
	BeforeAction:      "before_action",
	CrashAfterCommit:  "after_commit",
	LostResponse:      "before_ack",
	DuplicateDelivery: "dispatch",
	LateCompletion:    "before_action",
}

type FieldError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type ValidationError []FieldError

func (v ValidationError) Error() string {
	return fmt.Sprintf("invalid scenario (%d field errors)", len(v))
}

func Decode(data []byte, dst any, max int) error {
	if len(data) > max {
		return fmt.Errorf("JSON exceeds %d bytes", max)
	}
	if err := validateShape(data, dst); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("expected a single JSON document")
	}
	return nil
}

func ParseScenario(data []byte) (Scenario, error) {
	var s Scenario
	if err := Decode(data, &s, MaxScenario); err != nil {
		return s, ValidationError{{"scenario", err.Error()}}
	}
	return s, Validate(s)
}

func Validate(s Scenario) error {
	var problems ValidationError
	add := func(ok bool, path, message string) {
		if !ok {
			problems = append(problems, FieldError{path, message})
		}
	}

	b, err := json.Marshal(s)
	add(err == nil && len(b) <= MaxScenario, "scenario", "Scenario must fit in 64 KiB of JSON.")
	add(s.Version == SchemaVersion, "version", "Use schema version 1.")
	add(strings.TrimSpace(s.Name) != "" && len(s.Name) <= 100, "name", "Enter a name of up to 100 bytes.")
	add(s.Input != nil, "input", "Enter a JSON object.")
	add(validTree(s.Input, 0), "input", "Input may contain at most 24 levels of JSON.")
	add(s.Workers >= 1 && s.Workers <= 8, "workers", "Use 1 to 8 worker slots.")
	add(len(s.Steps) >= 1 && len(s.Steps) <= 24, "steps", "Add 1 to 24 steps.")

	prior := make(map[string]Step)
	for i, step := range s.Steps {
		p := fmt.Sprintf("steps.%d.", i)
		_, exists := prior[step.ID]
		add(identifier.MatchString(step.ID) && !exists, p+"id", "Use a unique ID starting with a letter, up to 40 letters, digits, underscores, or hyphens.")
		add(step.Action == Append || step.Action == Increment || step.Action == Assert, p+"action", "Choose an action.")
		add(identifier.MatchString(step.Target), p+"target", "Enter a target name starting with a letter, up to 40 letters, digits, underscores, or hyphens.")
		add(step.OperationKey == "" || identifier.MatchString(step.OperationKey), p+"operationKey", "Use a key starting with a letter, up to 40 letters, digits, underscores, or hyphens.")
		add(step.Policy == Idempotent || step.Policy == NonIdempotent, p+"policy", "Choose a target policy.")
		add(step.DurationMS >= 0 && step.DurationMS <= 60_000, p+"durationMs", "Use 0 to 60000 ms.")
		add(step.TimeoutMS >= 1 && step.TimeoutMS <= 60_000, p+"timeoutMs", "Use 1 to 60000 ms.")
		add(step.RetryLimit >= 0 && step.RetryLimit <= 4, p+"retryLimit", "Use 0 to 4 retries.")
		add(step.BackoffMS >= 0 && step.BackoffMS <= 60_000, p+"backoffMs", "Use 0 to 60000 ms.")
		switch {
		case !validTree(step.Value, 0):
			add(false, p+"value", "Value may contain at most 24 levels of JSON.")
		default:
			if err := checkReferences(step.Value, s.Input, prior); err != nil {
				add(false, p+"value", err.Error())
			} else if step.Action == Increment {
				_, integer := asInteger(step.Value)
				add(isReference(step.Value) || integer, p+"value", "Use an integer increment or a reference to one.")
			} else if step.Action == Assert {
				add(validAssertion(step.Value), p+"value", "Use an expected counter integer, a nonnegative record count, or a reference.")
			}
		}
		prior[step.ID] = step
	}

	add(len(s.Profiles) <= 12, "profiles", "Use at most 12 fault profiles.")
	names := map[string]bool{}
	for i, profile := range s.Profiles {
		p := fmt.Sprintf("profiles.%d.", i)
		add(strings.TrimSpace(profile.Name) != "" && len(profile.Name) <= 100 && !names[profile.Name], p+"name", "Enter a unique name of up to 100 bytes.")
		names[profile.Name] = true
		add(len(profile.Faults) <= 40, p+"faults", "Use at most 40 faults per profile.")
		seen := map[struct {
			step    string
			attempt int
		}]bool{}
		for j, fault := range profile.Faults {
			f := fmt.Sprintf("%sfaults.%d.", p, j)
			step, exists := prior[fault.Step]
			key := struct {
				step    string
				attempt int
			}{fault.Step, fault.Attempt}
			add(exists, f+"step", "Choose an existing step.")
			add(fault.Attempt >= 1 && fault.Attempt <= step.RetryLimit+1 && !seen[key], f+"attempt", "Use an available attempt with no other fault on this step.")
			seen[key] = true
			boundary, known := boundaries[fault.Kind]
			add(known && (step.Action != Assert || (fault.Kind != CrashAfterCommit && fault.Kind != LostResponse)), f+"kind", "Choose a fault supported by this action.")
			add(known && fault.Boundary == boundary, f+"boundary", "Use the boundary associated with this fault.")
			if fault.Kind == LateCompletion {
				add(fault.DelayMS > step.TimeoutMS+step.BackoffMS && fault.DelayMS <= 240_000, f+"delayMs", "Use a delay greater than timeout plus backoff, up to 240000 ms.")
			} else {
				add(fault.DelayMS == 0, f+"delayMs", "Delay applies to late completion only.")
			}
		}
	}
	add(s.ActiveProfile == "" || names[s.ActiveProfile], "activeProfile", "Choose an existing fault profile.")
	if s.Assertions != nil {
		if err := ValidatePolicy(s, *s.Assertions); err != nil {
			add(false, "assertions", err.Error())
		}
	}
	if len(problems) != 0 {
		return problems
	}
	return nil
}

func validTree(value any, depth int) bool {
	if depth > 24 {
		return false
	}
	switch v := value.(type) {
	case map[string]any:
		for _, item := range v {
			if !validTree(item, depth+1) {
				return false
			}
		}
	case []any:
		for _, item := range v {
			if !validTree(item, depth+1) {
				return false
			}
		}
	}
	return true
}

func isReference(value any) bool {
	object, ok := value.(map[string]any)
	if !ok || len(object) != 1 {
		return false
	}
	_, exists := object["$ref"]
	return exists
}

func validAssertion(value any) bool {
	if _, ok := asInteger(value); ok || isReference(value) {
		return true
	}
	object, ok := value.(map[string]any)
	if !ok || len(object) != 1 {
		return false
	}
	count, ok := asInteger(object["count"])
	return ok && count >= 0 || isReference(object["count"])
}

func asInteger(value any) (int64, bool) {
	switch v := value.(type) {
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case int64:
		return v, true
	case int:
		return int64(v), true
	}
	return 0, false
}

func referencePath(value any) ([]string, error) {
	path, ok := value.(string)
	if !ok || !strings.HasPrefix(path, "/") {
		return nil, errors.New("References must be JSON pointers such as /input/key or /steps/step-id/value.")
	}
	parts := strings.Split(path[1:], "/")
	for i, part := range parts {
		for j := 0; j < len(part); j++ {
			if part[j] == '~' && (j+1 == len(part) || part[j+1] != '0' && part[j+1] != '1') {
				return nil, errors.New("Use ~0 for ~ and ~1 for / inside references.")
			}
		}
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
	}
	return parts, nil
}

func lookup(v any, path []string) (any, bool) {
	for _, part := range path {
		switch value := v.(type) {
		case map[string]any:
			var exists bool
			v, exists = value[part]
			if !exists {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(value) || strconv.Itoa(i) != part {
				return nil, false
			}
			v = value[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func transform(value any, resolve func([]string) (any, error)) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		if ref, exists := v["$ref"]; exists {
			if len(v) != 1 {
				return nil, errors.New("A reference object can only contain $ref.")
			}
			path, err := referencePath(ref)
			if err != nil {
				return nil, err
			}
			return resolve(path)
		}
		out := make(map[string]any, len(v))
		// Sort keys so the first invalid reference is deterministic.
		for _, key := range sortedKeys(v) {
			var err error
			out[key], err = transform(v[key], resolve)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			var err error
			out[i], err = transform(item, resolve)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	default:
		return value, nil
	}
}

func checkReferences(v any, input map[string]any, prior map[string]Step) error {
	_, err := transform(v, func(path []string) (any, error) {
		if path[0] == "input" {
			if _, ok := lookup(input, path[1:]); ok {
				return nil, nil
			}
		}
		if path[0] == "steps" && len(path) >= 2 {
			if _, ok := prior[path[1]]; ok {
				return nil, nil
			}
		}
		return nil, fmt.Errorf("Reference /%s must resolve to input or an earlier step.", strings.Join(path, "/"))
	})
	return err
}
