package lab

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func imageOf(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	img := map[string][32]byte{}
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			img[path] = [32]byte{}
			return nil
		}
		contents, err := os.ReadFile(path)
		if err == nil {
			img[path] = sha256.Sum256(contents)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return img
}

func fixtureSQL(t *testing.T, path, sqlText string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(sqlText); err != nil {
		t.Fatal(err)
	}
}

func TestForeignCatalogAndUnsupportedSchemaPreserveFiles(t *testing.T) {
	for name, ddl := range map[string]string{
		"foreign unversioned":   "CREATE TABLE notes(body TEXT);",
		"unmarked wrong role":   engineSchema + "PRAGMA user_version=1;",
		"similar legacy schema": workspaceSchema + "CREATE TABLE other(k TEXT); PRAGMA user_version=1;",
		"foreign marker":        workspaceSchema + "PRAGMA application_id=123; PRAGMA user_version=2;",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			fixtureSQL(t, filepath.Join(root, "workspace.db"), ddl)
			before := imageOf(t, root)
			if w, err := Open(root); err == nil {
				w.Close()
				t.Fatal("adopted unrelated catalog")
			}
			if !reflect.DeepEqual(before, imageOf(t, root)) {
				t.Fatal("rejected open changed files")
			}
		})
	}
	t.Run("multiply linked", func(t *testing.T) {
		root := t.TempDir()
		source := filepath.Join(root, "other.db")
		fixtureSQL(t, source, workspaceSchema+"PRAGMA user_version=1")
		if err := os.Link(source, filepath.Join(root, "workspace.db")); err != nil {
			t.Fatal(err)
		}
		before := imageOf(t, root)
		if w, err := Open(root); err == nil {
			w.Close()
			t.Fatal("opened linked writable database")
		}
		if !reflect.DeepEqual(before, imageOf(t, root)) {
			t.Fatal("changed database files")
		}
	})
}

func TestReadOnlyObservesAbandonedRunWithoutRecovery(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	if w, err := OpenReadOnly(missing); err == nil {
		w.Close()
		t.Fatal("opened missing workspace")
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	w, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	id := newID()
	dir := filepath.Join(root, "runs", id)
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	r, err := openRun(dir, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	if err = r.start(id, "", basic(), time.Now()); err != nil {
		t.Fatal(err)
	}
	r.close()
	w.Close()
	before := imageOf(t, root)
	observe, err := OpenReadOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := observe.Inspect(id)
	if err != nil || summary.Outcome.Status != Running {
		t.Fatalf("inspect status=%v err=%v", summary.Outcome.Status, err)
	}
	if _, err := observe.Save("", 0, basic()); err == nil {
		t.Fatal("saved via read-only handle")
	}
	if _, err := observe.Run(basic(), ""); err == nil {
		t.Fatal("ran via read-only handle")
	}
	if _, err = observe.Export(id); !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
	observe.Close()
	if !reflect.DeepEqual(before, imageOf(t, root)) {
		t.Fatal("read-only inspection changed evidence")
	}
	recovered, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	summary, err = recovered.Inspect(id)
	if err != nil || summary.Outcome.Status != Incomplete {
		t.Fatalf("recovery=%v err=%v", summary.Outcome.Status, err)
	}
}

func TestVersionOneIdentityAndHonestLegacyLimitation(t *testing.T) {
	root := t.TempDir()
	w, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	run, err := w.Run(basic(), "")
	if err != nil {
		t.Fatal(err)
	}
	original, err := w.Export(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	dir := filepath.Join(root, "runs", run.ID)
	const v1 = "PRAGMA application_id=0; PRAGMA user_version=1;"
	fixtureSQL(t, filepath.Join(root, "workspace.db"), v1)
	fixtureSQL(t, filepath.Join(dir, "engine.db"), v1)
	fixtureSQL(t, filepath.Join(dir, "effects.db"), "DROP TABLE run_binding;"+v1)
	before := imageOf(t, root)
	legacy, err := OpenReadOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := legacy.Export(run.ID)
	legacy.Close()
	if err != nil || string(out) != string(original) {
		t.Fatalf("legacy export failed %v", err)
	}
	if !reflect.DeepEqual(before, imageOf(t, root)) {
		t.Fatal("read-only legacy open changed files")
	}
	writer, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Run(basic(), ""); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalVerificationDetectsStoredDisagreement(t *testing.T) {
	for name, tc := range map[string]struct{ file, statement string }{
		"target identity": {"effects.db", "UPDATE run_binding SET id='wrong'"},
		"counter":         {"effects.db", "UPDATE counters SET value=99"},
		"record":          {"effects.db", "UPDATE records SET value=x'30'"},
		"dedupe receipt":  {"effects.db", "UPDATE operations SET receipt=1"},
		"receipt only":    {"effects.db", "DELETE FROM receipts WHERE seq=2"},
		"event only":      {"engine.db", "DELETE FROM events WHERE seq=3"},
		"summary only":    {"engine.db", "UPDATE run SET attempts=900"},
		"cached blob":     {"engine.db", "UPDATE run SET recording='null'"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			w, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			run, err := w.Run(basic(), "")
			if err != nil {
				t.Fatal(err)
			}
			w.Close()
			fixtureSQL(t, filepath.Join(root, "runs", run.ID, tc.file), tc.statement)
			before := imageOf(t, root)
			observer, err := OpenReadOnly(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = observer.Inspect(run.ID); err == nil {
				t.Fatal("accepted divergent detail")
			}
			if _, err = observer.Export(run.ID); err == nil {
				t.Fatal("exported divergent evidence")
			}
			observer.Close()
			if !reflect.DeepEqual(before, imageOf(t, root)) {
				t.Fatal("failed verification changed files")
			}
		})
	}
}

func TestStrictEvidenceShapeAndPayloadNumbers(t *testing.T) {
	for name, data := range map[string]string{
		"duplicate":    `{"seq":1,"timeMs":0,"kind":"x","source":"engine","seq":1}`,
		"case alias":   `{"Seq":1,"timeMs":0,"kind":"x","source":"engine"}`,
		"missing zero": `{"seq":1,"kind":"x","source":"engine"}`,
		"null zero":    `{"seq":1,"timeMs":null,"kind":"x","source":"engine"}`,
	} {
		t.Run(name, func(t *testing.T) {
			var event Event
			if err := Decode([]byte(data), &event, MaxRecording); err == nil {
				t.Fatal("accepted ambiguous field")
			}
		})
	}
	var input map[string]any
	for _, raw := range []string{`{"a":{"x":1,"x":2}}`, `{"a":"\uD800"}`} {
		if err := Decode([]byte(raw), &input, MaxScenario); err == nil {
			t.Fatal("accepted ambiguous nested JSON")
		}
	}
	if err := Decode([]byte(`{"n":9223372036854775807}`), &input, MaxScenario); err != nil || input["n"] != json.Number("9223372036854775807") {
		t.Fatalf("number=%v err=%v", input["n"], err)
	}
	s := basic()
	s.Profiles = nil
	s.Steps = []Step{{ID: "check", Action: Assert, Policy: Idempotent, Target: "inventory", Value: json.Number("0"), TimeoutMS: 1}}
	run := executeTest(t, s)
	raw, err := json.Marshal(run.Recording)
	if err != nil {
		t.Fatal(err)
	}
	report, err := Replay(raw)
	if err != nil || !report.Verified {
		t.Fatalf("assert-only recording: %+v %v", report, err)
	}
}
