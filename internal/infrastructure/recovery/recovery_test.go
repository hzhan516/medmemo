package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/internal/infrastructure/secret"
)

type keys struct {
	data map[string][]byte
	err  error
}

func (k *keys) Get(name string) ([]byte, error) {
	if k.err != nil {
		return nil, k.err
	}
	if v, ok := k.data[name]; ok {
		return v, nil
	}
	return nil, secret.ErrNotFound
}
func (k *keys) Set(name string, value []byte) error { k.data[name] = value; return nil }
func (k *keys) Delete(name string) error            { delete(k.data, name); return nil }

// sameCode 用当前代码代替旧版读回器，只用于测试编排逻辑。
type sameCode struct {
	schemaErr error
	extra     string
}

func (v sameCode) Reader(int) (string, error) { return "test-reader", v.schemaErr }
func (v sameCode) Read(ctx context.Context, _ int, dir string, key []byte) ([]string, error) {
	records, err := recordsOf(ctx, filepath.Join(dir, dbName), key)
	if v.extra != "" {
		records = append(records, v.extra)
	}
	return records, err
}

type fixture struct {
	dir      string
	store    *keys
	service  *Service
	snapshot string
}

func write(t *testing.T, dir string, store secret.Store, statements ...string) {
	t.Helper()
	conn, err := database.NewSQLCipherConnector(dir, store)
	require.NoError(t, err)
	require.NoError(t, conn.Migrate(context.Background()))
	for _, statement := range statements {
		_, err := conn.DB().Exec(statement)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())
}

const (
	before = `INSERT INTO conversations (id, title, model, created_at, updated_at) VALUES ('before', 'kept', 'm', 1, 1)`
	after  = `INSERT INTO conversations (id, title, model, created_at, updated_at) VALUES ('after', 'later', 'm', 2, 2)`
)

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{dir: t.TempDir(), store: &keys{data: map[string][]byte{}}}
	write(t, f.dir, f.store, before)
	key, err := database.LoadKey(f.store)
	require.NoError(t, err)
	f.snapshot = dbName + ".v23.bak"
	require.NoError(t, database.WriteSnapshot(context.Background(), filepath.Join(f.dir, dbName),
		filepath.Join(f.dir, f.snapshot), key, database.Manifest{Kind: database.KindPreUpgrade, Completed: true}))
	write(t, f.dir, f.store, after)
	require.NoError(t, Request(f.dir))
	f.service = &Service{DataDir: f.dir, Store: f.store, Verifier: sameCode{}, Now: time.Now}
	return f
}

func (f *fixture) sum(t *testing.T) string {
	t.Helper()
	sum, err := database.FileSHA256(filepath.Join(f.dir, dbName))
	require.NoError(t, err)
	return sum
}

func (f *fixture) preserved(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(f.dir, database.RecoveryDir, "preserved-*.db"))
	require.NoError(t, err)
	return found
}

func TestRollback_ReplacesTheDatabaseAndKeepsACopyUntilItsDate(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	now := time.Now()
	f.service.Now = func() time.Time { return now }
	current := f.sum(t)

	plan, err := f.service.Prepare(ctx, f.snapshot)

	require.NoError(t, err)
	assert.Equal(t, 1, plan.LostConversations)
	assert.Equal(t, now.AddDate(0, 0, DefaultRetentionDays), plan.RetainUntil)
	assert.Equal(t, current, f.sum(t), "preparing changes nothing")
	assert.Empty(t, f.preserved(t))

	require.NoError(t, f.service.Confirm(ctx, plan.Token))

	restored, err := database.FileSHA256(filepath.Join(f.dir, f.snapshot))
	require.NoError(t, err)
	assert.Equal(t, restored, f.sum(t))
	require.Equal(t, []string{plan.PreservedPath}, f.preserved(t))
	key, err := database.LoadKey(f.store)
	require.NoError(t, err)
	_, err = database.VerifySnapshot(ctx, plan.PreservedPath, f.dir, key)
	assert.NoError(t, err, "the preserved copy is bound to this profile and can be found and verified")
	kept, err := recordsOf(ctx, plan.PreservedPath, key)
	require.NoError(t, err)
	assert.Len(t, kept, 2, "the later write is in the preserved copy")

	// in order: one second early, then on the date
	require.NoError(t, database.PurgePreserved(f.dir, key, plan.RetainUntil.Add(-time.Second)))
	assert.Len(t, f.preserved(t), 1)
	require.NoError(t, database.PurgePreserved(f.dir, key, plan.RetainUntil))
	assert.Empty(t, f.preserved(t))

	pending, err := Pending(f.dir)
	require.NoError(t, err)
	assert.True(t, pending, "a restart must not upgrade again on its own")
	status, err := f.service.Status(ctx)
	require.NoError(t, err)
	assert.True(t, status.RolledBack)
	require.NoError(t, f.service.ReUpgrade())
	require.NoError(t, f.service.Leave())
	pending, err = Pending(f.dir)
	require.NoError(t, err)
	assert.False(t, pending)
}

func TestRollback_RefusalsLeaveDatabaseAndKeyAlone(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*testing.T, *fixture){
		"key missing":    func(_ *testing.T, f *fixture) { f.store.data = map[string][]byte{} },
		"wrong key":      func(_ *testing.T, f *fixture) { f.store.data["db_key"] = make([]byte, 32) },
		"keyring locked": func(_ *testing.T, f *fixture) { f.store.err = errors.New("locked") },
		"no reader":      func(_ *testing.T, f *fixture) { f.service.Verifier = sameCode{schemaErr: ErrNoReader} },
		"reader differs": func(_ *testing.T, f *fixture) { f.service.Verifier = sameCode{extra: "c:other"} },
		"bad backup": func(t *testing.T, f *fixture) {
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, f.snapshot), []byte("junk"), 0o600))
		},
		"not a snapshot": func(_ *testing.T, f *fixture) { f.snapshot = "../" + dbName },
		"damaged database": func(t *testing.T, f *fixture) {
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, dbName), []byte("damaged"), 0o600))
		},
	}
	for name, arrange := range cases {
		f := newFixture(t)
		keysBefore := len(f.store.data)
		arrange(t, f)
		current := f.sum(t)
		if name == "key missing" {
			keysBefore = 0
		}

		_, err := f.service.Prepare(ctx, f.snapshot)

		assert.Error(t, err, name)
		assert.Equal(t, current, f.sum(t), name)
		assert.Len(t, f.store.data, keysBefore, name)
		assert.Empty(t, f.preserved(t), name)
		staged, err := filepath.Glob(filepath.Join(f.dir, database.RecoveryDir, "staging-*"))
		require.NoError(t, err)
		assert.Empty(t, staged, name)
	}
}

func TestConfirm_RefusesStaleOrUnsafeState(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*testing.T, *fixture, *Plan) func(){
		"cancelled": func(t *testing.T, f *fixture, _ *Plan) func() { require.NoError(t, f.service.Cancel()); return nil },
		"forged":    func(_ *testing.T, _ *fixture, p *Plan) func() { p.Token = "forged"; return nil },
		"new write": func(t *testing.T, f *fixture, _ *Plan) func() {
			write(t, f.dir, f.store, `UPDATE conversations SET title = 'edited' WHERE id = 'after'`)
			return nil
		},
		"staged copy edited": func(t *testing.T, f *fixture, p *Plan) func() {
			staged := filepath.Join(f.dir, database.RecoveryDir, "staging-"+p.Token, "data", dbName)
			require.NoError(t, os.WriteFile(staged, []byte("other"), 0o600))
			return nil
		},
		"database in use": func(t *testing.T, f *fixture, _ *Plan) func() {
			key, err := database.LoadKey(f.store)
			require.NoError(t, err)
			db, err := database.OpenEncrypted(filepath.Join(f.dir, dbName), key)
			require.NoError(t, err)
			conn, err := db.Conn(ctx)
			require.NoError(t, err)
			_, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE")
			require.NoError(t, err)
			return func() { _ = conn.Close(); _ = db.Close() }
		},
		"cannot preserve": func(t *testing.T, f *fixture, p *Plan) func() {
			// a directory where the copy should go makes the write fail
			require.NoError(t, os.Mkdir(f.service.plan.PreservedPath, 0o700))
			return func() { _ = os.Remove(p.PreservedPath) }
		},
	}
	for name, arrange := range cases {
		f := newFixture(t)
		plan, err := f.service.Prepare(ctx, f.snapshot)
		require.NoError(t, err, name)
		release := arrange(t, f, &plan)
		current := f.sum(t)

		err = f.service.Confirm(ctx, plan.Token)

		assert.Error(t, err, name)
		if release != nil {
			release()
		}
		assert.Equal(t, current, f.sum(t), name)
		assert.Empty(t, f.preserved(t), name)
	}
}

func TestStatus_TellsAnInterruptedSwapFromAFinishedOne(t *testing.T) {
	ctx := context.Background()
	for name, staged := range map[string]bool{"before the swap": true, "after the swap": false} {
		f := newFixture(t)
		current := f.sum(t)
		copyPath := filepath.Join(f.dir, database.RecoveryDir, "staging-x", "data", dbName)
		require.NoError(t, os.MkdirAll(filepath.Dir(copyPath), 0o700))
		if staged {
			require.NoError(t, os.WriteFile(copyPath, []byte("copy"), 0o600))
		}
		marker, err := json.Marshal(rolledBack{Snapshot: f.snapshot, Staged: copyPath})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, database.RecoveryDir, rolledBackFile), marker, 0o600))

		status, err := f.service.Status(ctx)

		require.NoError(t, err, name)
		assert.Equal(t, !staged, status.RolledBack, name)
		assert.Equal(t, staged, status.Notice != "", name)
		assert.NoFileExists(t, copyPath, name)
		assert.Equal(t, current, f.sum(t), name)
	}
}

func TestHelperVerifier_TrustsOnlyPinnedUnchangedReaders(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "reader"), []byte("binary"), 0o700))
	sum, err := database.FileSHA256(filepath.Join(dir, "reader"))
	require.NoError(t, err)
	good := ReaderEntry{Tag: "v1.1.3", Commit: pinnedReaders[10], Schema: 10, File: "reader", SHA256: sum}
	for name, edit := range map[string]func(*ReaderEntry){
		"other source": func(e *ReaderEntry) { e.Commit = "0000" },
		"changed file": func(e *ReaderEntry) { e.SHA256 = "0000" },
		"outside dir":  func(e *ReaderEntry) { e.File = "../reader" },
		"other schema": func(e *ReaderEntry) { e.Schema = 11 },
		"":             func(*ReaderEntry) {},
	} {
		entry := good
		edit(&entry)
		raw, err := json.Marshal([]ReaderEntry{entry})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600))

		_, err = HelperVerifier{Dir: dir}.Reader(10)

		if name == "" {
			assert.NoError(t, err)
		} else {
			assert.ErrorIs(t, err, ErrNoReader, name)
		}
	}
	_, err = HelperVerifier{Dir: t.TempDir()}.Reader(10)
	assert.ErrorIs(t, err, ErrNoReader, "nothing is downloaded")
}

// A client that ignores the lock writes after the copy was preserved: the swap must not happen.
func TestConfirm_RefusesAWriteMadeWhilePreserving(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	plan, err := f.service.Prepare(ctx, f.snapshot)
	require.NoError(t, err)
	var current string
	f.service.Now = func() time.Time {
		write(t, f.dir, f.store, `UPDATE conversations SET title = 'late' WHERE id = 'after'`)
		current = f.sum(t)
		return time.Now()
	}

	err = f.service.Confirm(ctx, plan.Token)

	assert.ErrorIs(t, err, ErrPlanStale)
	assert.Equal(t, current, f.sum(t))
	pending, err := f.service.Status(ctx)
	require.NoError(t, err)
	assert.False(t, pending.RolledBack)
}

func TestStatus_RemovesExpiredCopiesWhileStillRolledBack(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	plan, err := f.service.Prepare(ctx, f.snapshot)
	require.NoError(t, err)
	require.NoError(t, f.service.Confirm(ctx, plan.Token))
	f.service.Now = func() time.Time { return plan.RetainUntil.Add(time.Second) }

	_, err = f.service.Status(ctx)

	require.NoError(t, err)
	assert.Empty(t, f.preserved(t))
}

// A copy cut off by a crash is still a full copy of health data.
func TestStatus_RemovesPartialCopies(t *testing.T) {
	f := newFixture(t)
	partial := filepath.Join(f.dir, database.RecoveryDir, "preserved-1.db.partial")
	require.NoError(t, os.WriteFile(partial, []byte("x"), 0o600))

	_, err := f.service.Status(context.Background())

	require.NoError(t, err)
	assert.NoFileExists(t, partial)
}
