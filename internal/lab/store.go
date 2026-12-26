package lab

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound         = errors.New("record not found")
	ErrConflict         = errors.New("scenario changed since it was opened")
	ErrIncomplete       = errors.New("run has no completed recording")
	ErrInvalidRecording = errors.New("invalid recording")
	runID               = regexp.MustCompile("^[a-f0-9]{32}$")
)

const workspaceSchema = `
CREATE TABLE scenarios (
    id TEXT PRIMARY KEY, revision INTEGER NOT NULL, updated TEXT NOT NULL, scenario BLOB NOT NULL
);`

const engineSchema = `
CREATE TABLE run (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    id TEXT NOT NULL, scenario_id TEXT NOT NULL, name TEXT NOT NULL, scenario BLOB NOT NULL,
    started TEXT NOT NULL, finished TEXT, status TEXT NOT NULL, time_ms INTEGER NOT NULL DEFAULT 0,
    message TEXT NOT NULL DEFAULT '', attempts INTEGER NOT NULL DEFAULT 0, recording BLOB
);
CREATE TABLE events (seq INTEGER PRIMARY KEY, data BLOB NOT NULL);
CREATE TABLE active (
    step TEXT PRIMARY KEY, attempt INTEGER NOT NULL, token TEXT NOT NULL, lease_until INTEGER NOT NULL
);`

const effectsSchema = `
CREATE TABLE receipts (seq INTEGER PRIMARY KEY, data BLOB NOT NULL);
CREATE TABLE operations (key TEXT PRIMARY KEY, fingerprint BLOB NOT NULL, receipt INTEGER NOT NULL REFERENCES receipts);
CREATE TABLE counters (target TEXT PRIMARY KEY, value INTEGER NOT NULL);
CREATE TABLE records (target TEXT NOT NULL, ordinal INTEGER NOT NULL, value BLOB NOT NULL, PRIMARY KEY (target, ordinal));
`

func safeDatabasePath(path string) error {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			return fmt.Errorf("invalid database or journal file %s", filepath.Base(path+suffix))
		}
	}
	return nil
}

func openDB(path, mode, schema string) (*sql.DB, error) {
	if err := safeDatabasePath(path); err != nil {
		return nil, err
	}
	if mode == "ro" {
		if err := checkReadOnlyHeader(path); err != nil {
			return nil, err
		}
	}
	if mode == "rwc" {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			if err := file.Close(); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	address := url.URL{Scheme: "file", Path: path}
	q := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(5000)", "foreign_keys(ON)", "trusted_schema(OFF)"}}
	if mode != "ro" {
		q.Add("_pragma", "synchronous(FULL)")
		q.Set("_txlock", "immediate")
	}
	address.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", address.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := checkSchema(db, schema, mode == "rwc" && info.Size() == 0); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func SQLiteVersion() (string, string, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return "", "", err
	}
	defer db.Close()
	var version, source string
	err = db.QueryRow("SELECT sqlite_version(), sqlite_source_id()").Scan(&version, &source)
	return version, source, err
}

type Workspace struct {
	path     string
	catalog  *sql.DB
	readOnly bool
}

// Open initializes a workspace or recovers abandoned runs in an existing one.
func Open(path string) (*Workspace, error) { return openWorkspace(path, false) }

// OpenReadOnly opens an existing workspace without initialization or recovery.
func OpenReadOnly(path string) (*Workspace, error) { return openWorkspace(path, true) }

func openWorkspace(path string, readOnly bool) (*Workspace, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	mode := "rwc"
	if readOnly {
		mode = "ro"
		err = checkDirectory(path)
	} else {
		err = ensureDirectory(path)
	}
	if err != nil {
		return nil, err
	}
	runs := filepath.Join(path, "runs")
	err = checkDirectory(runs)
	missingRuns := errors.Is(err, os.ErrNotExist)
	if err != nil && (readOnly || !missingRuns) {
		return nil, err
	}
	catalogPath := filepath.Join(path, "workspace.db")
	if !readOnly && !missingRuns {
		if _, err := os.Lstat(catalogPath); errors.Is(err, os.ErrNotExist) {
			entries, err := os.ReadDir(runs)
			if err != nil {
				return nil, err
			}
			if len(entries) != 0 {
				return nil, errors.New("workspace with runs is missing its catalog")
			}
		}
	}
	catalog, err := openDB(catalogPath, mode, workspaceSchema)
	if err != nil {
		return nil, err
	}
	w := &Workspace{path: path, catalog: catalog, readOnly: readOnly}
	if !readOnly {
		if err = ensureDirectory(runs); err == nil {
			err = w.recover()
		}
		if err != nil {
			w.Close()
			return nil, err
		}
	}
	return w, nil
}

func ensureDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return checkDirectory(dir)
}

func checkDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("workspace directory must be a real directory writable only by its owner: %s", dir)
	}
	return nil
}

func (w *Workspace) Close() error { return w.catalog.Close() }

func newID() string {
	buf := make([]byte, 16)
	rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (w *Workspace) Save(id string, revision int, s Scenario) (SavedScenario, error) {
	if w.readOnly {
		return SavedScenario{}, errors.New("workspace is read-only")
	}
	if err := Validate(s); err != nil {
		return SavedScenario{}, err
	}
	if id != "" && !runID.MatchString(id) {
		return SavedScenario{}, ErrNotFound
	}
	data, err := json.Marshal(s)
	if err != nil {
		return SavedScenario{}, err
	}
	now := time.Now().UTC()
	if id == "" {
		id = newID()
		revision = 0
		_, err = w.catalog.Exec("INSERT INTO scenarios (id, revision, updated, scenario) VALUES (?, 1, ?, ?)", id, now.Format(time.RFC3339Nano), data)
	} else {
		var result sql.Result
		result, err = w.catalog.Exec("UPDATE scenarios SET revision = revision + 1, updated = ?, scenario = ? WHERE id = ? AND revision = ?", now.Format(time.RFC3339Nano), data, id, revision)
		if err == nil {
			count, countErr := result.RowsAffected()
			err = countErr
			if err == nil && count == 0 {
				err = ErrConflict
			}
		}
	}
	return SavedScenario{id, revision + 1, now, s}, err
}

type scanner interface{ Scan(...any) error }

func scanScenario(row scanner) (SavedScenario, error) {
	var record SavedScenario
	var body []byte
	var updated string
	if err := row.Scan(&record.ID, &record.Revision, &updated, &body); err != nil {
		return record, err
	}
	var err error
	record.Updated, err = time.Parse(time.RFC3339Nano, updated)
	if err == nil {
		record.Scenario, err = ParseScenario(body)
	}
	return record, err
}

func (w *Workspace) Scenario(id string) (SavedScenario, error) {
	out, err := scanScenario(w.catalog.QueryRow("SELECT id, revision, updated, scenario FROM scenarios WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

func (w *Workspace) Scenarios() ([]SavedScenario, error) {
	rows, err := w.catalog.Query("SELECT id, revision, updated, scenario FROM scenarios ORDER BY updated DESC, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SavedScenario{}
	for rows.Next() {
		r, err := scanScenario(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type runStores struct {
	engine  *sql.DB
	effects *sql.DB
}

func openRun(dir, mode string) (runStores, error) {
	engine, err := openDB(filepath.Join(dir, "engine.db"), mode, engineSchema)
	if err != nil {
		return runStores{}, err
	}
	effects, err := openDB(filepath.Join(dir, "effects.db"), mode, effectsSchema)
	if err != nil {
		engine.Close()
		return runStores{}, err
	}
	r := runStores{engine, effects}
	if mode != "rwc" {
		if err := r.checkIdentity(filepath.Base(dir)); err != nil {
			r.close()
			return runStores{}, err
		}
	}
	return r, nil
}

func (r runStores) close() {
	r.engine.Close()
	r.effects.Close()
}

func (r runStores) start(id, scenarioID string, s Scenario, now time.Time) error {
	return r.startVersion(id, scenarioID, s, now, EngineVersion)
}
func (r runStores) startVersion(id, scenarioID string, s Scenario, now time.Time, version string) error {
	if version == LegacyEngine {
		version = ""
	}
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if _, err := r.effects.Exec("INSERT INTO run_binding(singleton,id) VALUES(1,?)", id); err != nil {
		return err
	}
	tx, err := r.engine.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO run (singleton, id, scenario_id, name, scenario, started, status) VALUES (1, ?, ?, ?, ?, ?, ?)", id, scenarioID, s.Name, body, now.Format(time.RFC3339Nano), Running); err != nil {
		return err
	}
	if err := insertEvent(tx, Event{Seq: 1, Source: "engine", Kind: "run_started", Message: version}); err != nil {
		return err
	}
	return tx.Commit()
}

func insertEvent(tx *sql.Tx, event Event) error {
	b, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO events (seq, data) VALUES (?, ?)", event.Seq, b)
	return err
}

func (w *Workspace) runDir(id string) (string, error) {
	if !runID.MatchString(id) {
		return "", ErrNotFound
	}
	dir := filepath.Join(w.path, "runs", id)
	if err := checkDirectory(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrNotFound
		}
		return "", err
	}
	return dir, nil
}

func (w *Workspace) runIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(w.path, "runs"))
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, entry := range entries {
		if entry.IsDir() && runID.MatchString(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}

func lockDir(path string) (*os.File, error) {
	d, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (w *Workspace) Run(s Scenario, scenarioID string) (RunDetail, error) {
	return w.run(s, scenarioID, EngineVersion)
}

// Import verifies the file before running its pinned scheduler into a new,
// independent pair of stores. Existing runs are never resumed or replaced.
func (w *Workspace) Import(raw []byte) (RunDetail, ReplayResult, error) {
	result, err := Replay(raw)
	if err != nil || !result.Verified {
		return RunDetail{}, result, err
	}
	recorded, err := ParseRecording(raw)
	if err != nil {
		return RunDetail{}, result, err
	}
	detail, err := w.run(recorded.Scenario, "", recorded.Engine)
	if err == nil && !equalJSON(detail.Recording, recorded) {
		err = errors.New("imported execution disagrees with verified recording")
	}
	return detail, result, err
}

func (w *Workspace) run(s Scenario, scenarioID, version string) (RunDetail, error) {
	if w.readOnly {
		return RunDetail{}, errors.New("workspace is read-only")
	}
	if err := Validate(s); err != nil {
		return RunDetail{}, err
	}
	id := newID()
	dir := filepath.Join(w.path, "runs", id)
	stage := filepath.Join(w.path, "runs", ".new-"+id)
	if err := os.Mkdir(stage, 0700); err != nil {
		return RunDetail{}, err
	}
	defer os.RemoveAll(stage)
	lock, err := lockDir(stage)
	if err != nil {
		return RunDetail{}, err
	}
	defer lock.Close()
	r, err := openRun(stage, "rwc")
	if err != nil {
		return RunDetail{}, err
	}
	err = r.startVersion(id, scenarioID, s, time.Now().UTC(), version)
	// Close connections before moving their file paths.
	r.close()
	if err != nil {
		return RunDetail{}, err
	}
	if err := os.Rename(stage, dir); err != nil {
		return RunDetail{}, err
	}
	r, err = openRun(dir, "rw")
	if err != nil {
		return RunDetail{}, err
	}
	defer r.close()
	if _, err := executeVersion(r, s, version); err != nil {
		return RunDetail{}, errors.Join(err, r.interrupt())
	}
	return r.read()
}

func (w *Workspace) recover() error {
	ids, err := w.runIDs()
	if err != nil {
		return err
	}
	for _, id := range ids {
		dir, err := w.runDir(id)
		if err != nil {
			return err
		}
		lock, err := lockDir(dir)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			continue
		}
		if err != nil {
			return err
		}
		err = recoverRun(dir)
		lock.Close()
		if err != nil {
			return fmt.Errorf("recover run %s: %w", id, err)
		}
	}
	return nil
}

func recoverRun(dir string) error {
	// The writable open lets SQLite recover either store's rollback journal first.
	r, err := openRun(dir, "rw")
	if err != nil {
		return err
	}
	defer r.close()
	return r.interrupt()
}

func (r runStores) interrupt() error {
	tx, err := r.engine.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	if err := tx.QueryRow("SELECT status FROM run").Scan(&status); err != nil || status != Running {
		return err
	}
	var latest int64
	var raw []byte
	err = r.effects.QueryRow("SELECT data FROM receipts ORDER BY seq DESC LIMIT 1").Scan(&raw)
	if err == nil {
		var receipt Receipt
		if err := json.Unmarshal(raw, &receipt); err != nil {
			return err
		}
		latest = receipt.TimeMS
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	const reason = "Process stopped before the run recorded a terminal outcome."
	result, err := tx.Exec("UPDATE run SET status = ?, finished = ?, message = ?, time_ms = max(time_ms, ?) WHERE status = ?", Incomplete, time.Now().UTC().Format(time.RFC3339Nano), reason, latest, Running)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	var event Event
	if err := tx.QueryRow("SELECT time_ms, (SELECT max(seq)+1 FROM events) FROM run").Scan(&event.TimeMS, &event.Seq); err != nil {
		return err
	}
	event.Source, event.Kind, event.Message = "engine", "run_incomplete", reason
	if _, err := tx.Exec("DELETE FROM active"); err != nil {
		return err
	}
	if err := insertEvent(tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

const summarySQL = "SELECT id, scenario_id, name, started, finished, status, time_ms, message, attempts FROM run"

func scanSummary(row scanner) (RunSummary, error) {
	var s RunSummary
	var started string
	var finished sql.NullString
	err := row.Scan(&s.ID, &s.ScenarioID, &s.Name, &started, &finished, &s.Outcome.Status, &s.Outcome.TimeMS, &s.Outcome.Message, &s.Attempts)
	if err != nil {
		return s, err
	}
	s.Started, err = time.Parse(time.RFC3339Nano, started)
	if err == nil && finished.Valid {
		t, parseErr := time.Parse(time.RFC3339Nano, finished.String)
		s.Finished, err = &t, parseErr
	}
	return s, err
}

func (w *Workspace) Runs() ([]RunSummary, error) {
	ids, err := w.runIDs()
	if err != nil {
		return nil, err
	}
	out := make([]RunSummary, 0, len(ids))
	for _, id := range ids {
		dir, err := w.runDir(id)
		if err != nil {
			return nil, err
		}
		db, err := openDB(filepath.Join(dir, "engine.db"), "ro", engineSchema)
		if err != nil {
			return nil, err
		}
		s, err := scanSummary(db.QueryRow(summarySQL))
		db.Close()
		if err != nil {
			return nil, err
		}
		if s.ID != id {
			return nil, errors.New("run directory and engine ID disagree")
		}
		out = append(out, s)
	}
	sortRuns(out)
	return out, nil
}

type rowsReader interface {
	Query(string, ...any) (*sql.Rows, error)
}

func readEntries[T Event | Receipt](db rowsReader, query string) ([]T, error) {
	rows, err := db.Query(query, MaxRecording)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []T{}
	remaining := MaxRecording
	for rows.Next() {
		var seq int
		var data []byte
		if err := rows.Scan(&seq, &data); err != nil {
			return nil, err
		}
		if len(data) == 0 || len(data) > remaining || seq != len(result)+1 || seq > 4096 {
			return nil, errors.New("invalid stored evidence sequence or size")
		}
		remaining -= len(data)
		var entry T
		if err := Decode(data, &entry, MaxRecording); err != nil {
			return nil, err
		}
		switch e := any(entry).(type) {
		case Event:
			if e.Seq != seq {
				return nil, errors.New("stored event sequence disagrees with its row")
			}
		case Receipt:
			if e.Seq != seq {
				return nil, errors.New("stored receipt sequence disagrees with its row")
			}
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

const eventRows = "SELECT seq, CASE WHEN length(data)<=? THEN data END FROM events ORDER BY seq"
const receiptRows = "SELECT seq, CASE WHEN length(data)<=? THEN data END FROM receipts ORDER BY seq"

func (r runStores) read() (RunDetail, error) {
	detail, _, err := r.readEvidence()
	return detail, err
}

func (r runStores) readEvidence() (RunDetail, []byte, error) {
	engine, err := r.engine.Begin()
	if err != nil {
		return RunDetail{}, nil, err
	}
	defer engine.Rollback()
	summary, err := scanSummary(engine.QueryRow(summarySQL))
	if err != nil {
		return RunDetail{}, nil, err
	}
	var blob, scenario []byte
	var recordingSize int
	if err := engine.QueryRow("SELECT coalesce(length(recording),0), CASE WHEN length(recording)<=? THEN recording END, CASE WHEN length(scenario)<=? THEN scenario END FROM run", MaxRecording, MaxScenario).Scan(&recordingSize, &blob, &scenario); err != nil {
		return RunDetail{}, nil, err
	}
	if recordingSize > MaxRecording {
		return RunDetail{}, nil, errors.New("stored recording exceeds size limit")
	}
	pinned, err := ParseScenario(scenario)
	if err != nil {
		return RunDetail{}, nil, err
	}
	if summary.Name != pinned.Name {
		return RunDetail{}, nil, errors.New("run name disagrees with its pinned scenario")
	}
	events, err := readEntries[Event](engine, eventRows)
	if err != nil {
		return RunDetail{}, nil, err
	}
	target, err := r.effects.Begin()
	if err != nil {
		return RunDetail{}, nil, err
	}
	defer target.Rollback()
	receipts, err := readEntries[Receipt](target, receiptRows)
	if err != nil {
		return RunDetail{}, nil, err
	}
	version, engineVersion := RecordingVersion, EngineVersion
	if len(events) == 0 || events[0].Kind != "run_started" {
		return RunDetail{}, nil, errors.New("missing initial run event")
	}
	if events[0].Message == "" {
		version, engineVersion = 1, LegacyEngine
	} else if events[0].Message != EngineVersion {
		return RunDetail{}, nil, errors.New("incompatible scheduler version")
	}
	observed := Recording{Version: version, Engine: engineVersion, Scenario: pinned, Outcome: summary.Outcome, Events: events, Receipts: receipts}
	out := RunDetail{RunSummary: summary, Recording: observed}
	switch summary.Outcome.Status {
	case Running, Incomplete:
		if len(blob) != 0 {
			return RunDetail{}, nil, errors.New("unfinished run contains a completed recording")
		}
		return out, nil, nil
	case Succeeded, Failed:
		if err := observed.seal(); err != nil {
			return RunDetail{}, nil, err
		}
		out.Recording = observed
		cached, err := ParseRecording(blob)
		if err != nil {
			return RunDetail{}, nil, err
		}
		if !equalJSON(observed, cached) {
			return RunDetail{}, nil, errors.New("cached recording disagrees with persisted run evidence")
		}
		started := 0
		for _, e := range events {
			if e.Kind == "attempt_started" {
				started++
			}
		}
		if summary.Finished == nil || started != summary.Attempts || len(events) == 0 || events[len(events)-1].Kind != "run_"+summary.Outcome.Status || events[len(events)-1].TimeMS != summary.Outcome.TimeMS {
			return RunDetail{}, nil, errors.New("completed run summary disagrees with event stream")
		}
		if err := verifyTarget(target, receipts); err != nil {
			return RunDetail{}, nil, err
		}
		return out, blob, nil
	default:
		return RunDetail{}, nil, errors.New("unrecognized stored run status")
	}
}

func (w *Workspace) inspectEvidence(id string) (RunDetail, []byte, error) {
	dir, err := w.runDir(id)
	if err != nil {
		return RunDetail{}, nil, err
	}
	r, err := openRun(dir, "ro")
	if err != nil {
		return RunDetail{}, nil, err
	}
	defer r.close()
	return r.readEvidence()
}

func (w *Workspace) Inspect(id string) (RunDetail, error) {
	detail, _, err := w.inspectEvidence(id)
	return detail, err
}

func (w *Workspace) Export(id string) ([]byte, error) {
	_, blob, err := w.inspectEvidence(id)
	if err == nil && len(blob) == 0 {
		return nil, ErrIncomplete
	}
	return blob, err
}
