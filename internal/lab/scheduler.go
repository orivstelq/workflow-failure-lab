package lab

import (
	"container/heap"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

type phase uint8

// Insertion order breaks ties within a phase. At a shared timestamp, leases
// expire first, then work completes, then dispatch uses the available slots.
const (
	expire phase = iota
	complete
	dispatch
)

type job struct {
	at     int64
	order  int
	phase  phase
	step   int
	number int
	work   *attempt
}

type queue []job

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	a, b := q[i], q[j]
	if a.at != b.at {
		return a.at < b.at
	}
	if a.phase != b.phase {
		return a.phase < b.phase
	}
	return a.order < b.order
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(v any)   { *q = append(*q, v.(job)) }
func (q *queue) Pop() any {
	old := *q
	last := old[len(old)-1]
	old[len(old)-1] = job{}
	*q = old[:len(old)-1]
	return last
}

type attempt struct {
	number, worker int
	lease          int64
	token          string
	value          any
	failure        string
	fault          Fault
	settled, freed bool
}

type simulation struct {
	legacy bool
	owners map[string]int
	runStores
	scenario              Scenario
	jobs                  queue
	pending               *job
	inserted, issued, seq int
	now                   int64
	workers               []bool
	results               map[string]any
	outcome               Outcome
}

func execute(stores runStores, scenario Scenario) (Recording, error) {
	return executeVersion(stores, scenario, EngineVersion)
}
func executeVersion(stores runStores, scenario Scenario, version string) (Recording, error) {
	s := simulation{legacy: version == LegacyEngine,
		runStores: stores, scenario: scenario, seq: 1,
		workers: make([]bool, scenario.Workers), results: make(map[string]any),
	}
	s.enqueue(job{phase: dispatch, number: 1})
	for s.jobs.Len() > 0 {
		j := heap.Pop(&s.jobs).(job)
		if j.phase == expire && j.work.settled || j.phase == complete && j.work.freed {
			continue
		}
		s.now = j.at
		var err error
		switch j.phase {
		case dispatch:
			err = s.startAttempt(j)
		case complete:
			err = s.finishWork(j)
		case expire:
			err = s.expireWork(j)
		}
		if err != nil {
			return Recording{}, err
		}
	}
	if s.outcome.Status == "" || s.pending != nil {
		return Recording{}, errors.New("scheduler stopped before reaching a terminal outcome")
	}
	return s.finish()
}

func (s *simulation) enqueue(j job) {
	s.inserted++
	j.order = s.inserted
	heap.Push(&s.jobs, j)
}

func (s *simulation) fault(step string, number int) Fault {
	for _, profile := range s.scenario.Profiles {
		if profile.Name == s.scenario.ActiveProfile {
			for _, fault := range profile.Faults {
				if fault.Step == step && fault.Attempt == number {
					return fault
				}
			}
			break
		}
	}
	return Fault{}
}

func (s *simulation) startAttempt(j job) error {
	step := s.scenario.Steps[j.step]
	slot := -1
	for i, busy := range s.workers {
		if !busy {
			slot = i
			break
		}
	}
	if slot < 0 {
		s.pending = &j
		return s.write(Event{Source: "simulator", Kind: "worker_queued", Step: step.ID, Attempt: j.number}, nil)
	}
	s.issued++
	a := &attempt{
		number: j.number, worker: slot + 1, lease: s.now + step.TimeoutMS,
		token: fmt.Sprintf("lease-%04d", s.issued), fault: s.fault(step.ID, j.number),
	}
	var err error
	a.value, err = transform(step.Value, func(path []string) (any, error) {
		env := map[string]any{"input": s.scenario.Input, "steps": s.results}
		if value, ok := lookup(env, path); ok {
			return value, nil
		}
		return nil, errors.New("A reference did not resolve at runtime.")
	})
	if err != nil {
		a.failure = err.Error()
	}
	s.workers[slot] = true
	if s.owners == nil {
		s.owners = map[string]int{}
	}
	s.owners[a.token] = a.worker
	e := s.event("engine", "attempt_started", step, a)
	e.Message = fmt.Sprintf("Lease expires at %d ms.", a.lease)
	err = s.write(e, func(tx *sql.Tx, _ *Event) error {
		if _, err := tx.Exec("INSERT INTO active (step, attempt, token, lease_until) VALUES (?, ?, ?, ?)", step.ID, a.number, a.token, a.lease); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE run SET attempts = attempts+1")
		return err
	})
	if err != nil {
		return err
	}
	if a.fault.Kind == DuplicateDelivery {
		if err := s.write(s.event("simulator", "duplicate_delivered", step, a), nil); err != nil {
			return err
		}
	}
	j.work = a
	j.at, j.phase = a.lease, expire
	s.enqueue(j)
	j.at, j.phase = s.now+step.DurationMS, complete
	if a.fault.Kind == LateCompletion {
		j.at = s.now + a.fault.DelayMS
		e := s.event("simulator", "completion_delayed", step, a)
		e.Message = fmt.Sprintf("Action will finish at %d ms, even if the lease expires.", j.at)
		if err := s.write(e, nil); err != nil {
			return err
		}
	}
	if a.fault.Kind == DuringAttempt {
		j.at = s.now + min(step.TimeoutMS, step.DurationMS)/2
	}
	if a.fault.Kind == BeforeAction {
		j.at = s.now
	}
	s.enqueue(j)
	return nil
}

func (s *simulation) release(a *attempt) {
	a.freed = true
	s.workers[a.worker-1] = false
	if s.pending != nil {
		next := *s.pending
		s.pending = nil
		next.at = s.now
		s.enqueue(next)
	}
}

func (s *simulation) expireWork(j job) error {
	a := j.work
	step := s.scenario.Steps[j.step]
	accepted, err := s.settle("lease_timeout", step, a, actionResult{failure: "Attempt lease expired."})
	if err != nil || !accepted {
		return err
	}
	if !s.legacy {
		if err := s.write(s.event("engine", "attempt_timed_out", step, a), nil); err != nil {
			return err
		}
	}
	if !a.freed && a.fault.Kind != LateCompletion {
		s.release(a)
		if err := s.write(s.event("simulator", "work_aborted", step, a), nil); err != nil {
			return err
		}
	}
	return s.retry(j, "Attempt lease expired.")
}

func (s *simulation) finishWork(j job) error {
	a := j.work
	step := s.scenario.Steps[j.step]
	s.release(a)
	if a.fault.Kind == BeforeAction {
		cause := "Injected failure before action."
		ev := s.event("simulator", "failure_before_action", step, a)
		ev.Message = cause
		if err := s.write(ev, nil); err != nil {
			return err
		}
		return s.abort(j, cause)
	}
	if a.fault.Kind == DuringAttempt {
		if err := s.write(s.event("simulator", "worker_failed", step, a), nil); err != nil {
			return err
		}
		return s.abort(j, "Injected worker failure during attempt.")
	}
	count := 1
	if a.fault.Kind == DuplicateDelivery {
		count = 2
	}
	var result actionResult
	for i := 0; i < count; i++ {
		if !s.legacy {
			if err := s.write(s.event("worker", "operation_started", step, a), nil); err != nil {
				return err
			}
		}
		current, err := s.apply(step, *a, s.now)
		if err != nil {
			return err
		}
		if i == 0 {
			result = current
		}
		kind := "action_returned"
		switch {
		case current.failure != "":
			kind = "action_rejected"
		case current.deduplicated && (s.legacy || a.fault.Kind != CrashAfterCommit && a.fault.Kind != LostResponse):
			kind = "receipt_reused"
		case a.fault.Kind == CrashAfterCommit:
			kind = "worker_crash"
		case a.fault.Kind == LostResponse:
			kind = "response_lost"
		}
		if !s.legacy && current.deduplicated && kind != "receipt_reused" {
			reused := s.event("simulator", "receipt_reused", step, a)
			reused.Receipt = current.receipt
			if err := s.write(reused, nil); err != nil {
				return err
			}
		}
		ev := s.event("simulator", kind, step, a)
		ev.Receipt, ev.Message = current.receipt, current.failure
		switch kind {
		case "worker_crash", "response_lost":
			ev.Message = "The engine will wait for the lease to expire."
		}
		if err := s.write(ev, nil); err != nil {
			return err
		}
		if !s.legacy && kind != "worker_crash" && kind != "response_lost" {
			response := s.event("worker", "response_received", step, a)
			response.Receipt, response.Message = current.receipt, current.failure
			if err := s.write(response, nil); err != nil {
				return err
			}
		}
	}
	if a.settled {
		_, err := s.settle("acknowledged", step, a, result)
		return err
	}
	if result.failure != "" {
		return s.abort(j, result.failure)
	}
	if a.fault.Kind == CrashAfterCommit || a.fault.Kind == LostResponse {
		return nil // The engine can act only when this lease expires.
	}
	accepted, err := s.settle("acknowledged", step, a, result)
	if err != nil || !accepted {
		return err
	}
	s.results[step.ID] = result.value
	if j.step+1 < len(s.scenario.Steps) {
		s.enqueue(job{at: s.now, phase: dispatch, step: j.step + 1, number: 1})
	} else {
		s.outcome = Outcome{Status: Succeeded}
	}
	return nil
}

func (s *simulation) abort(j job, cause string) error {
	ok, err := s.settle("attempt_aborted", s.scenario.Steps[j.step], j.work, actionResult{failure: cause})
	if err != nil || !ok {
		return err
	}
	return s.retry(j, cause)
}

func (s *simulation) retry(j job, cause string) error {
	step := s.scenario.Steps[j.step]
	if j.number > step.RetryLimit {
		s.outcome = Outcome{Status: Failed, Message: cause}
		ev := s.event("engine", "retry_exhausted", step, j.work)
		ev.Message = cause
		return s.write(ev, nil)
	}
	due := s.now + step.BackoffMS
	ev := s.event("engine", "retry_scheduled", step, j.work)
	ev.Message = fmt.Sprintf("Attempt %d eligible at %d ms.", j.number+1, due)
	if err := s.write(ev, nil); err != nil {
		return err
	}
	s.enqueue(job{at: due, phase: dispatch, step: j.step, number: j.number + 1})
	return nil
}

func (s *simulation) event(source, kind string, step Step, a *attempt) Event {
	return Event{Source: source, Kind: kind, Step: step.ID, Attempt: a.number, Token: a.token, Worker: a.worker}
}

// The persisted attempt, token, and lease fence decides whether a completion
// can advance the workflow. The acknowledgment event shares its transaction.
func (s *simulation) settle(kind string, step Step, a *attempt, action actionResult) (bool, error) {
	ev := s.event("engine", kind, step, a)
	ev.Receipt, ev.Message = action.receipt, action.failure
	query := "DELETE FROM active WHERE step = ? AND attempt = ? AND token = ? AND lease_until > ?"
	if kind == "lease_timeout" {
		query = "DELETE FROM active WHERE step = ? AND attempt = ? AND token = ? AND lease_until <= ?"
	}
	// The worker must own a known token before attempting the persisted fence.
	var accepted bool
	err := s.write(ev, func(tx *sql.Tx, e *Event) error {
		if owner, known := s.owners[a.token]; !known || owner != a.worker {
			e.Kind = "stale_completion"
			e.Message = "Completion rejected by worker ownership."
			return nil
		}
		result, err := tx.Exec(query, step.ID, a.number, a.token, s.now)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		accepted = n == 1
		if !accepted && err == nil {
			e.Kind = "stale_completion"
			e.Message = "Completion rejected by the active attempt and lease fence."
			if action.failure != "" {
				e.Message += " " + action.failure
			}
		}
		return err
	})
	if err == nil && accepted {
		a.settled = true
	}
	return accepted, err
}

func (s *simulation) write(e Event, update func(*sql.Tx, *Event) error) error {
	e.Seq, e.TimeMS = s.seq+1, s.now
	tx, err := s.engine.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if update != nil {
		if err := update(tx, &e); err != nil {
			return err
		}
	}
	if err := insertEvent(tx, e); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE run SET time_ms = ?", s.now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.seq++
	return nil
}

func (s *simulation) finish() (Recording, error) {
	s.outcome.TimeMS = s.now
	engine := EngineVersion
	if s.legacy {
		engine = LegacyEngine
	}
	record := Recording{Version: RecordingVersion, Engine: engine, Scenario: s.scenario, Outcome: s.outcome}
	var err error
	record.Events, err = readEntries[Event](s.engine, eventRows)
	if err != nil {
		return record, err
	}
	record.Receipts, err = readEntries[Receipt](s.effects, receiptRows)
	if err != nil {
		return record, err
	}
	end := Event{Seq: s.seq + 1, TimeMS: s.now, Source: "engine", Kind: "run_" + s.outcome.Status, Message: s.outcome.Message}
	record.Events = append(record.Events, end)
	if err := record.seal(); err != nil {
		return record, err
	}
	b, err := json.Marshal(record)
	if err != nil {
		return record, err
	}
	if len(b) > MaxRecording {
		return record, errors.New("recording exceeds size limit")
	}
	tx, err := s.engine.Begin()
	if err != nil {
		return record, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE run SET status = ?, time_ms = ?, finished = ?, message = ?, recording = ? WHERE status = ?", s.outcome.Status, s.now, time.Now().UTC().Format(time.RFC3339Nano), s.outcome.Message, b, Running); err != nil {
		return record, err
	}
	if err := insertEvent(tx, end); err != nil {
		return record, err
	}
	return record, tx.Commit()
}

type ReplayResult struct {
	Verified bool        `json:"verified"`
	Mismatch *Difference `json:"mismatch"`
}

func Replay(raw []byte) (ReplayResult, error) {
	recorded, err := ParseRecording(raw)
	if err != nil {
		return ReplayResult{}, err
	}
	dir, err := os.MkdirTemp("", "wflab-replay-")
	if err != nil {
		return ReplayResult{}, err
	}
	defer os.RemoveAll(dir)
	r, err := openRun(dir, "rwc")
	if err != nil {
		return ReplayResult{}, err
	}
	defer r.close()
	if err := r.startVersion("", "", recorded.Scenario, time.Now().UTC(), recorded.Engine); err != nil {
		return ReplayResult{}, err
	}
	observed, err := executeVersion(r, recorded.Scenario, recorded.Engine)
	if err != nil {
		return ReplayResult{}, err
	}
	var mismatch *Difference
	if recorded.ScenarioDigest != observed.ScenarioDigest {
		mismatch = &Difference{"scenarioDigest", recorded.ScenarioDigest, observed.ScenarioDigest}
	} else {
		mismatch = firstEvidenceDifference(recorded, observed, true)
	}
	if mismatch == nil && !equalJSON(recorded.Outcome, observed.Outcome) {
		mismatch = &Difference{"outcome", recorded.Outcome, observed.Outcome}
	}
	if mismatch == nil && !equalJSON(recorded.Findings, observed.Findings) {
		mismatch = &Difference{"findings", recorded.Findings, observed.Findings}
	}
	return ReplayResult{mismatch == nil, mismatch}, nil
}

type traceEntry struct {
	path string
	data any
}

// At the same virtual time, committed evidence immediately precedes its first
// referencing observation. Unobserved receipts retain their target timestamp.
func trace(r Recording) []traceEntry {
	out := make([]traceEntry, 0, len(r.Events)+len(r.Receipts))
	receipt := 0
	for i, e := range r.Events {
		for receipt < len(r.Receipts) {
			p := r.Receipts[receipt]
			if p.Seq != e.Receipt && p.TimeMS >= e.TimeMS && e.Kind != "run_incomplete" {
				break
			}
			out = append(out, traceEntry{fmt.Sprintf("receipts[%d]", receipt), p})
			receipt++
		}
		out = append(out, traceEntry{fmt.Sprintf("events[%d]", i), e})
	}
	for ; receipt < len(r.Receipts); receipt++ {
		out = append(out, traceEntry{fmt.Sprintf("receipts[%d]", receipt), r.Receipts[receipt]})
	}
	return out
}

func firstEvidenceDifference(a, b Recording, includeReceiptPolicy bool) *Difference {
	left, right := trace(a), trace(b)
	for i := 0; i < max(len(left), len(right)); i++ {
		if i == len(left) {
			return &Difference{right[i].path, nil, right[i].data}
		}
		if i == len(right) {
			return &Difference{left[i].path, left[i].data, nil}
		}
		if left[i].path != right[i].path || !equalEvidence(left[i].data, right[i].data, includeReceiptPolicy) {
			return &Difference{left[i].path, left[i].data, right[i].data}
		}
	}
	return nil
}

// The run comparison already shows policy changes separately. Replay checks the
// full receipt, including the policy that produced it.
func equalEvidence(left, right any, includeReceiptPolicy bool) bool {
	if !includeReceiptPolicy {
		l, lok := left.(Receipt)
		r, rok := right.(Receipt)
		if lok && rok {
			l.Policy, r.Policy = "", ""
			return equalJSON(l, r)
		}
	}
	return equalJSON(left, right)
}
