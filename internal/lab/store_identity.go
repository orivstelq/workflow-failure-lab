package lab

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const bindingSchema = "CREATE TABLE run_binding (singleton INTEGER PRIMARY KEY CHECK (singleton = 1), id TEXT NOT NULL);"

// A WAL database may need SQLite to initialize shared memory even when opened
// read-only. WFLab writes rollback-journal databases.
func checkReadOnlyHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var header [20]byte
	_, err = io.ReadFull(f, header[:])
	if err != nil {
		return fmt.Errorf("incomplete SQLite file header: %w", err)
	}
	if header[18] == 2 || header[19] == 2 {
		return errors.New("read-only inspection requires a rollback-journal database")
	}
	return nil
}

func roleID(schema string) int {
	switch schema {
	case workspaceSchema:
		return 0x57464c43 // WFLC, catalog
	case engineSchema:
		return 0x57464c45 // WFLE, engine
	case effectsSchema:
		return 0x57464c54 // WFLT, target
	default:
		panic("unknown WFLab store role")
	}
}

func checkSchema(db *sql.DB, schema string, initialize bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version, appID int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err = tx.QueryRow("PRAGMA application_id").Scan(&appID); err != nil {
		return err
	}
	want := schema
	if schema == effectsSchema && version != 1 {
		want += bindingSchema
	}
	switch {
	case version == 0 && appID == 0 && initialize:
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM sqlite_schema").Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return errors.New("refusing to initialize a nonempty database schema")
		}
		if _, err = tx.Exec(want); err != nil {
			return err
		}
		if _, err = tx.Exec(fmt.Sprintf("PRAGMA application_id = %d; PRAGMA user_version = 2", roleID(schema))); err != nil {
			return err
		}
	case version == 1 && appID == 0, version == 2 && appID == roleID(schema):
		if err := matchSchema(tx, want); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported SQLite store identity or version %d", version)
	}
	return tx.Commit()
}

// SQLite retains the table declarations at creation. Both release schemas
// have fixed SQL and no user-defined indexes, triggers or views.
func matchSchema(tx *sql.Tx, schema string) error {
	expected := map[string]bool{}
	normalize := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, decl := range strings.Split(schema, ";") {
		if key := normalize(decl); key != "" {
			expected[key] = true
		}
	}
	rows, err := tx.Query("SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\'")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ddl string
		if err = rows.Scan(&ddl); err != nil {
			return err
		}
		k := normalize(ddl)
		if !expected[k] {
			return errors.New("unrecognized WFLab database schema")
		}
		delete(expected, k)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(expected) != 0 {
		return errors.New("missing WFLab database tables")
	}
	return nil
}

func (r runStores) checkIdentity(dirName string) error {
	var engine string
	if err := r.engine.QueryRow("SELECT id FROM run WHERE singleton = 1").Scan(&engine); err != nil {
		return err
	}
	if runID.MatchString(dirName) && dirName != engine {
		return errors.New("run directory and engine ID disagree")
	}
	var version int
	if err := r.effects.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	var engineVersion int
	if err := r.engine.QueryRow("PRAGMA user_version").Scan(&engineVersion); err != nil {
		return err
	}
	if version != engineVersion {
		return errors.New("run store schema generations disagree")
	}
	if version == 2 {
		var target string
		if err := r.effects.QueryRow("SELECT id FROM run_binding WHERE singleton = 1").Scan(&target); err != nil {
			return err
		}
		if engine != target {
			return errors.New("engine and target identify different runs")
		}
	}
	return nil
}
