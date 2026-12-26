package lab

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
)

var errTargetEvidence = errors.New("stored target state disagrees with committed receipts")

// Verify completed target projections in one SQL snapshot. Lookups use the
// primary keys, and final counts detect extra rows absent from the receipts.
func verifyTarget(tx *sql.Tx, receipts []Receipt) error {
	counters := map[string]int64{}
	ordinals := map[string]int{}
	keys := map[string]bool{}
	records := 0
	for _, r := range receipts {
		switch r.Action {
		case Increment:
			var delta int64
			if err := Decode(r.Payload, &delta, maxPayload); err != nil {
				return errTargetEvidence
			}
			old := counters[r.Target]
			if delta > 0 && old > math.MaxInt64-delta || delta < 0 && old < math.MinInt64-delta {
				return errTargetEvidence
			}
			counters[r.Target] = old + delta
			if !equalJSON(r.Result, map[string]int64{"value": old + delta}) {
				return errTargetEvidence
			}
		case Append:
			ordinals[r.Target]++
			n := ordinals[r.Target]
			records++
			var match bool
			if err := tx.QueryRow("SELECT value = ? FROM records WHERE target = ? AND ordinal = ?", []byte(r.Payload), r.Target, n).Scan(&match); err != nil {
				return err
			}
			if !match || !equalJSON(r.Result, map[string]int{"index": n}) {
				return errTargetEvidence
			}
		default:
			return errTargetEvidence
		}
		switch r.Policy {
		case Idempotent:
			if keys[r.Key] {
				return errTargetEvidence
			}
			keys[r.Key] = true
			fingerprint, err := json.Marshal(struct {
				Action string          `json:"action"`
				Target string          `json:"target"`
				Value  json.RawMessage `json:"value"`
			}{r.Action, r.Target, r.Payload})
			if err != nil {
				return err
			}
			var stored []byte
			var receipt int
			if err := tx.QueryRow("SELECT CASE WHEN length(fingerprint)<=? THEN fingerprint END, receipt FROM operations WHERE key=?", MaxScenario, r.Key).Scan(&stored, &receipt); err != nil {
				return err
			}
			if receipt != r.Seq || !bytes.Equal(stored, fingerprint) {
				return errTargetEvidence
			}
		case NonIdempotent:
		default:
			return errTargetEvidence
		}
	}
	for name, want := range counters {
		var actual int64
		if err := tx.QueryRow("SELECT value FROM counters WHERE target=?", name).Scan(&actual); err != nil {
			return err
		}
		if actual != want {
			return errTargetEvidence
		}
	}
	var c, r, o int
	if err := tx.QueryRow("SELECT (SELECT count(*) FROM counters),(SELECT count(*) FROM records),(SELECT count(*) FROM operations)").Scan(&c, &r, &o); err != nil {
		return err
	}
	if c != len(counters) || r != records || o != len(keys) {
		return errTargetEvidence
	}
	return nil
}
