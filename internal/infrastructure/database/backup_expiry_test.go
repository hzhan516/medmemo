package database

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPurgeBackupsBefore_RemovesOnlyExpiredDatabaseCopies(t *testing.T) {
	dir := t.TempDir()
	connector := &SQLCipherConnector{path: filepath.Join(dir, "medmemo.db")}
	now := time.Now()
	old, recent := now.AddDate(0, 0, -31), now.AddDate(0, 0, -1)
	files := map[string]time.Time{
		"medmemo.db":                 old,
		"medmemo.db.v19.bak":         old,
		"medmemo.db.v18.bak.partial": old,
		"medmemo.db.backup":          old,
		"medmemo.db.v20.bak":         recent,
		"notes.bak":                  old,
	}
	for name, modified := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}

	if err := connector.PurgeBackupsBefore(now.AddDate(0, 0, -30)); err != nil {
		t.Fatal(err)
	}

	for name, kept := range map[string]bool{
		"medmemo.db": true, "medmemo.db.v20.bak": true, "notes.bak": true,
		"medmemo.db.v19.bak": false, "medmemo.db.v18.bak.partial": false, "medmemo.db.backup": false,
	} {
		_, err := os.Stat(filepath.Join(dir, name))
		if exists := err == nil; exists != kept {
			t.Errorf("%s: exists=%v, want %v", name, exists, kept)
		}
	}
}
