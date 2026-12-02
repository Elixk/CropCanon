package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCropCanonMessageMigrationRoundTrip(t *testing.T) {
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, root)
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			var db *sql.DB
			migration := "migrations/sqlite/000053_message_cropcanon_results"
			if backend == "sqlite" {
				path := filepath.Join(t.TempDir(), "messages.db")
				require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: path}))
				db = openSQLiteDB(t, path)
			} else {
				dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("requires a disposable PostgreSQL migration database")
				}
				require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))
				var err error
				db, err = sql.Open("postgres", dsn)
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Close() })
				migration = "migrations/versioned/000136_message_cropcanon_results"
			}
			tx, err := db.Begin()
			require.NoError(t, err)
			defer tx.Rollback()
			_, err = tx.Exec(`INSERT INTO messages (id, request_id, session_id, role, content, verification, agristats)
				VALUES ('cropcanon-migration-fixture', 'req', 'sess', 'assistant', 'preserve text', '{"status":"supported"}', '{"matched":true}')`)
			require.NoError(t, err)
			var verification, stats string
			require.NoError(t, tx.QueryRow(`SELECT verification, agristats FROM messages WHERE id='cropcanon-migration-fixture'`).Scan(&verification, &stats))
			require.JSONEq(t, `{"status":"supported"}`, verification)
			require.JSONEq(t, `{"matched":true}`, stats)
			down, err := os.ReadFile(filepath.Join(root, migration+".down.sql"))
			require.NoError(t, err)
			_, err = tx.Exec(string(down))
			require.NoError(t, err)
			columns := func() []string {
				rows, err := tx.Query("SELECT * FROM messages LIMIT 0")
				require.NoError(t, err)
				defer rows.Close()
				names, err := rows.Columns()
				require.NoError(t, err)
				return names
			}
			require.NotContains(t, columns(), "verification")
			require.NotContains(t, columns(), "agristats")
			up, err := os.ReadFile(filepath.Join(root, migration+".up.sql"))
			require.NoError(t, err)
			_, err = tx.Exec(string(up))
			require.NoError(t, err)
			require.Contains(t, columns(), "verification")
			require.Contains(t, columns(), "agristats")
			var content string
			require.NoError(t, tx.QueryRow(`SELECT content FROM messages WHERE id='cropcanon-migration-fixture'`).Scan(&content))
			require.Equal(t, "preserve text", content)
		})
	}
}
