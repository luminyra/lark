// Package dbtest gives each integration test its own migrated PostgreSQL
// schema in the database named by LARK_TEST_DATABASE_URL.
package dbtest

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib" // registers pgx
	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
)

// URL creates an empty schema and returns a connection URL whose
// search_path selects it. The schema is dropped when the test ends.
func URL(t testing.TB) string {
	t.Helper()
	dsn := os.Getenv("LARK_TEST_DATABASE_URL")
	base, err := url.Parse(dsn)
	if err != nil || dsn == "" {
		t.Fatal("set LARK_TEST_DATABASE_URL or run make integration")
	}
	root, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the integration database")
	}
	t.Cleanup(func() { _ = root.Close() })
	schema := "test_" + strings.ReplaceAll(uuid.NewV7().String(), "-", "")
	if _, err := root.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("cannot create the integration schema")
	}
	t.Cleanup(func() {
		if _, err := root.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cannot drop the integration schema")
		}
	})
	params := base.Query()
	params.Set("search_path", schema)
	base.RawQuery = params.Encode()
	return base.String()
}

// DB returns a cask database on a fresh, migrated schema.
func DB(t testing.TB) *cask.DB {
	t.Helper()
	db, err := cask.Open("pgx", cask.PoolConfig{URL: URL(t), MaxOpenConns: 10, MaxIdleConns: 10}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal("cannot open the integration schema")
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(t.Context(), migrations.FS); err != nil {
		t.Fatalf("cannot migrate: %v", err)
	}
	return db
}
