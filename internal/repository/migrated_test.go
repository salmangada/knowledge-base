package repository

import (
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/salman/knowledge-base/migrations"
)

// newMigratedTestDB connects to TEST_DATABASE_URL, creates a throwaway schema
// and applies every migration in filename order, the way the server does at
// startup. It applies them twice, because the server re-runs all migrations on
// every start and they must stay idempotent. It skips when the variable is
// unset.
func newMigratedTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db, _ := newMigratedTestSchema(t)
	return db
}

// openInSchema opens an extra pool whose connections all use schema, for
// tests that need several connections at once (newMigratedTestDB has one).
func openInSchema(t *testing.T, schema string, conns int) *sqlx.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	db, err := sqlx.Connect("postgres", url+sep+"search_path="+schema+",public")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	db.SetMaxOpenConns(conns)
	t.Cleanup(func() { db.Close() })
	return db
}

// newMigratedTestSchema is newMigratedTestDB that also returns the schema name.
func newMigratedTestSchema(t *testing.T) (*sqlx.DB, string) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := sqlx.Connect("postgres", url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// One connection, so SET search_path applies to every query.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	schema := "migtest_" + hex.EncodeToString(b)
	ensureSharedExtensions(t, db)
	if _, err := db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`)
		db.Close()
	})
	if _, err := db.Exec(`SET search_path TO ` + schema + `, public`); err != nil {
		t.Fatalf("set search_path: %v", err)
	}

	entries, err := fs.ReadDir(migrations.UpFS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".up.sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for round := 1; round <= 2; round++ {
		for _, f := range files {
			sqlBytes, err := migrations.UpFS.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(string(sqlBytes)); err != nil {
				t.Fatalf("apply %s (round %d): %v", f, round, err)
			}
		}
	}
	return db, schema
}

// ensureSharedExtensions installs the extensions the migrations use into
// public. Otherwise the first migration installs them into its throwaway
// schema, and they vanish when that schema is dropped while tests in other
// schemas (other packages run in parallel) still need them.
func ensureSharedExtensions(t *testing.T, db *sqlx.DB) {
	t.Helper()
	// Extensions are per database: created in one test's schema, they would
	// be invisible to the next. In public, every test schema sees them.
	for _, ext := range []string{`"uuid-ossp"`, `pg_trgm`} {
		if _, err := db.Exec(`CREATE EXTENSION IF NOT EXISTS ` + ext + ` WITH SCHEMA public`); err != nil {
			t.Fatalf("create extension %s: %v", ext, err)
		}
	}
}
