package database

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jmoiron/sqlx"
	migrations "github.com/salman/knowledge-base/migrations"
)

// freshDB creates an empty database on TEST_DATABASE_URL's server and drops
// it after the test.
func freshDB(t *testing.T) *sqlx.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	admin, err := sqlx.Connect("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("kbmig_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	i := strings.LastIndex(url, "/")
	q := strings.Index(url[i:], "?")
	dbURL := url[:i+1] + name
	if q >= 0 {
		dbURL += url[i+q:]
	}
	db, err := sqlx.Connect("postgres", dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		admin.Exec("DROP DATABASE " + name) //nolint:errcheck
		admin.Close()
	})
	return db
}

func TestMigrateRunsEachFileOnce(t *testing.T) {
	db := freshDB(t)
	ctx := context.Background()
	// Not re-runnable: a second run would fail on the existing table.
	src := fstest.MapFS{"001_a.up.sql": {Data: []byte("CREATE TABLE a (id INT); INSERT INTO a VALUES (1);")}}
	for i := 0; i < 2; i++ {
		if err := Migrate(ctx, db, src); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	var rows int
	if err := db.Get(&rows, "SELECT count(*) FROM a"); err != nil || rows != 1 {
		t.Fatalf("a has %d rows (%v), want 1", rows, err)
	}

	// A failing migration is rolled back and not recorded, and the ones
	// before it stay applied; once fixed, it runs on the next start.
	src["002_b.up.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE b (id INT); SELECT no_such_column FROM a;")}
	if err := Migrate(ctx, db, src); err == nil || !strings.Contains(err.Error(), "002_b") {
		t.Fatalf("want an error naming 002_b, got %v", err)
	}
	var exists bool
	db.Get(&exists, "SELECT to_regclass('b') IS NOT NULL") //nolint:errcheck
	if exists {
		t.Fatal("the failed migration's table must be rolled back")
	}
	src["002_b.up.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE b (id INT);")}
	if err := Migrate(ctx, db, src); err != nil {
		t.Fatal(err)
	}
	var versions []string
	db.Select(&versions, "SELECT version FROM app_migrations ORDER BY version") //nolint:errcheck
	if strings.Join(versions, ",") != "001_a.up.sql,002_b.up.sql" {
		t.Fatalf("recorded %v", versions)
	}
}

func TestMigrateRealMigrationsTwice(t *testing.T) {
	db := freshDB(t)
	for i := 0; i < 2; i++ {
		if err := Migrate(context.Background(), db, migrations.UpFS); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
}

// A database migrated before app_migrations existed re-runs every file
// once, which must succeed.
func TestMigrateAdoptsAnUntrackedDatabase(t *testing.T) {
	db := freshDB(t)
	ctx := context.Background()
	if err := Migrate(ctx, db, migrations.UpFS); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE app_migrations"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db, migrations.UpFS); err != nil {
		t.Fatalf("adopting an existing schema: %v", err)
	}
}
