package database

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pooledConnections = 8

func TestSQLCipherConnector_SettingsApplyToEveryPooledConnection(t *testing.T) {
	ctx := context.Background()
	conn, err := NewSQLCipherConnector(t.TempDir(), newMockSecretStore())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	for range pooledConnections {
		c, err := conn.DB().Conn(ctx) // 保持占用，迫使连接池开出新连接
		require.NoError(t, err)
		defer func() { _ = c.Close() }()
		var timeout, foreignKeys int
		require.NoError(t, c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout))
		require.NoError(t, c.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys))
		assert.Equal(t, 30000, timeout)
		assert.Equal(t, 1, foreignKeys)
	}
}

func TestSQLCipherConnector_ConcurrentWritersWaitInsteadOfFailing(t *testing.T) {
	ctx := context.Background()
	conn, err := NewSQLCipherConnector(t.TempDir(), newMockSecretStore())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = conn.DB().Exec("CREATE TABLE n (v INTEGER)")
	require.NoError(t, err)

	write := func() error {
		tx, err := conn.DB().BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var count int
		// 先读后写：延迟事务在这里升级锁时会立即报 busy
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM n").Scan(&count); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO n VALUES (?)", count); err != nil {
			return err
		}
		return tx.Commit()
	}

	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for range 10 {
		wg.Go(func() {
			for range 20 {
				if err := write(); err != nil {
					errs <- err
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}
