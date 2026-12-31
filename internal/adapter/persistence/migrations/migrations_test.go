package migrations_test

import (
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
)

// TestReleased fails when a migration changed that was released: deployed
// databases refuse it. Add those of a release here.
func TestReleased(t *testing.T) {
	released := []struct{ name, checksum string }{
		{"0001_init.sql", "8915aaf699500931cc2dcd95af74dbb2a94c74a0c9fba6aaeffe32d863198a1a"},
		{"0002_uploads.sql", "09c31d17ae3763a4e1fa7d83de05c8b8e3ab2a051f054c1f549a1436c5173708"},
	}
	files, err := cask.Migrations(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < len(released) {
		t.Fatalf("%d migrations of the %d released", len(files), len(released))
	}
	for i, want := range released {
		if got := files[i]; got.Name != want.name || got.Checksum != want.checksum {
			t.Errorf("%s with the checksum %s was released as %s with %s: put the change in a new file", got.Name, got.Checksum, want.name, want.checksum)
		}
	}
}
