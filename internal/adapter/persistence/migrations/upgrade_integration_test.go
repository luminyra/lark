//go:build integration

package migrations_test

import (
	"testing"
	"testing/fstest"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
)

// TestUpgrade keeps the conversation and message of a v0.19.0 database
// across an upgrade and a second startup with no pending migrations.
func TestUpgrade(t *testing.T) {
	ctx := t.Context()
	const name = "0001_init.sql"
	const checksum = "8915aaf699500931cc2dcd95af74dbb2a94c74a0c9fba6aaeffe32d863198a1a"
	scripts, err := cask.Migrations(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) == 0 || scripts[0].Name != name || scripts[0].Checksum != checksum {
		t.Fatal("v0.19.0 baseline changed: append a migration instead")
	}
	initial, err := migrations.FS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	db := casktest.Open(t, "LARK_TEST_DATABASE_URL", fstest.MapFS{name: {Data: initial}})
	if _, err := db.Pool().ExecContext(ctx, `
INSERT INTO conversations (id, app_id, type, max_seq, msg_count, created_at, updated_at)
    VALUES (7, 'shop', 2, 1, 1, now(), now());
INSERT INTO messages (conversation_id, seq, id, sender_id, kind, client_msg_id, content, msg_count, created_at)
    VALUES (7, 1, 42, 'ada', 1, 'send-1', '{"text":"hello"}', 1, now());`); err != nil {
		t.Fatal(err)
	}
	for start := range 2 {
		if err := db.Migrate(ctx, migrations.FS); err != nil {
			t.Fatal(err)
		}
		var preserved bool
		if err := db.Pool().QueryRowContext(ctx, `
SELECT count(*) = 1
FROM conversations c JOIN messages m ON c.id = m.conversation_id
WHERE c.app_id = 'shop' AND m.id = 42 AND m.seq = c.max_seq AND m.msg_count = c.msg_count
  AND m.sender_id = 'ada' AND m.client_msg_id = 'send-1' AND m.content->>'text' = 'hello'`).Scan(&preserved); err != nil {
			t.Fatal(err)
		}
		if !preserved {
			t.Fatalf("startup %d lost the conversation and message", start+1)
		}
	}
}
