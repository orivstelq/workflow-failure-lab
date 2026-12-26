package lab

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

type actionResult struct {
	receipt      int
	deduplicated bool
	value        map[string]any
	failure      string
}

func (r runStores) apply(s Step, a attempt, now int64) (actionResult, error) {
	if a.failure != "" {
		return actionResult{failure: a.failure}, nil
	}
	budget := maxPayload
	if !fitsPayload(a.value, &budget) {
		return actionResult{failure: "Resolved value exceeds 8 KiB."}, nil
	}
	payload, err := json.Marshal(a.value)
	if err != nil {
		return actionResult{}, err
	}
	if len(payload) > maxPayload {
		return actionResult{failure: "Resolved value exceeds 8 KiB."}, nil
	}

	if s.Action == Assert {
		return assertValue(r.effects, s.Target, a.value)
	}
	key := s.OperationKey
	if key == "" {
		key = s.ID
	}
	tx, err := r.effects.Begin()
	if err != nil {
		return actionResult{}, err
	}
	defer tx.Rollback()
	fingerprint, err := json.Marshal(struct {
		Action string `json:"action"`
		Target string `json:"target"`
		Value  any    `json:"value"`
	}{s.Action, s.Target, a.value})
	if err != nil {
		return actionResult{}, err
	}
	if s.Policy == Idempotent {
		var prior, body []byte
		err := tx.QueryRow("SELECT o.fingerprint, r.data FROM operations o JOIN receipts r ON r.seq = o.receipt WHERE o.key = ?", key).Scan(&prior, &body)
		if err == nil {
			if !bytes.Equal(prior, fingerprint) {
				return actionResult{failure: keyConflict}, nil
			}
			var receipt Receipt
			var value map[string]any
			if err := Decode(body, &receipt, MaxRecording); err != nil {
				return actionResult{}, err
			}
			err = Decode(receipt.Result, &value, MaxRecording)
			return actionResult{receipt: receipt.Seq, deduplicated: true, value: value}, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return actionResult{}, err
		}
	}
	var value map[string]any
	switch s.Action {
	case Append:
		var ordinal int64
		err := tx.QueryRow("SELECT coalesce(max(ordinal), 0)+1 FROM records WHERE target = ?", s.Target).Scan(&ordinal)
		if err != nil {
			return actionResult{}, err
		}
		if _, err := tx.Exec("INSERT INTO records (target, ordinal, value) VALUES (?, ?, ?)", s.Target, ordinal, payload); err != nil {
			return actionResult{}, err
		}
		value = map[string]any{"index": ordinal}
	case Increment:
		delta, ok := asInteger(a.value)
		if !ok {
			return actionResult{failure: "Increment requires an integer."}, nil
		}
		var old int64
		err := tx.QueryRow("SELECT value FROM counters WHERE target = ?", s.Target).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return actionResult{}, err
		}
		if (delta > 0 && old > math.MaxInt64-delta) || (delta < 0 && old < math.MinInt64-delta) {
			return actionResult{failure: "Counter would overflow a signed 64-bit integer."}, nil
		}
		next := old + delta
		if _, err := tx.Exec("INSERT INTO counters (target, value) VALUES (?, ?) ON CONFLICT(target) DO UPDATE SET value = excluded.value", s.Target, next); err != nil {
			return actionResult{}, err
		}
		value = map[string]any{"value": next}
	default:
		return actionResult{}, fmt.Errorf("unknown action %q", s.Action)
	}
	var seq int
	if err := tx.QueryRow("SELECT coalesce(max(seq), 0)+1 FROM receipts").Scan(&seq); err != nil {
		return actionResult{}, err
	}
	result, err := json.Marshal(value)
	if err != nil {
		return actionResult{}, err
	}
	receipt := Receipt{seq, now, s.ID, a.number, a.token, key, s.Action, s.Target, s.Policy, payload, result}
	b, err := json.Marshal(receipt)
	if err != nil {
		return actionResult{}, err
	}
	if _, err := tx.Exec("INSERT INTO receipts (seq, data) VALUES (?, ?)", seq, b); err != nil {
		return actionResult{}, err
	}
	if s.Policy == Idempotent {
		if _, err := tx.Exec("INSERT INTO operations (key, fingerprint, receipt) VALUES (?, ?, ?)", key, fingerprint, seq); err != nil {
			return actionResult{}, err
		}
	}
	return actionResult{receipt: seq, value: value}, tx.Commit()
}

func assertValue(db *sql.DB, target string, expected any) (actionResult, error) {
	if mapValue, ok := expected.(map[string]any); ok && len(mapValue) == 1 {
		if count, ok := asInteger(mapValue["count"]); ok && count >= 0 {
			var actual int64
			if err := db.QueryRow("SELECT count(*) FROM records WHERE target = ?", target).Scan(&actual); err != nil {
				return actionResult{}, err
			}
			if actual != count {
				return actionResult{failure: fmt.Sprintf("Expected %d records, found %d.", count, actual)}, nil
			}
			return actionResult{value: map[string]any{"value": actual}}, nil
		}
	}
	want, ok := asInteger(expected)
	if !ok {
		return actionResult{failure: "Assert requires an integer counter value or an object with a nonnegative count."}, nil
	}
	var actual int64
	err := db.QueryRow("SELECT value FROM counters WHERE target = ?", target).Scan(&actual)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return actionResult{}, err
	}
	if actual != want {
		return actionResult{failure: fmt.Sprintf("Expected counter %d, found %d.", want, actual)}, nil
	}
	return actionResult{value: map[string]any{"value": actual}}, nil
}

const keyConflict = "Idempotency key reused with different input."
