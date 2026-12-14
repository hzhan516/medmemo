//go:build readback

// 用旧标签自己的代码写入和读回。需要 make test-readback 先编译好读写程序。
package recovery

import (
	"context"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/infrastructure/database"
)

func requiredDir(t *testing.T, name string) string {
	t.Helper()
	dir := os.Getenv(name)
	require.NotEmpty(t, dir, "%s must point at binaries built by scripts/build/build-readback.sh", name)
	return dir
}

func TestOldRelease_WriteUpgradeRollBackReadAgain(t *testing.T) {
	ctx := context.Background()
	readers, seeders := requiredDir(t, "MEDMEMO_READBACK_DIR"), requiredDir(t, "MEDMEMO_SEED_DIR")
	for schema, tag := range map[int]string{10: "v1.1.3", 15: "v1.1.10-rc.13"} {
		t.Run(tag, func(t *testing.T) {
			dir, store := t.TempDir(), &keys{data: map[string][]byte{}}
			key := []byte(strings.Repeat("k", 32))
			store.data["db_key"] = key
			seed := exec.Command(filepath.Join(seeders, "medmemo-readback-"+tag), dir)
			seed.Stdin = strings.NewReader(hex.EncodeToString(key))
			seed.Env = []string{"HOME=" + t.TempDir()}
			output, err := seed.CombinedOutput()
			require.NoError(t, err, string(output))
			original, err := recordsOf(ctx, filepath.Join(dir, dbName), key)
			require.NoError(t, err)
			require.Len(t, original, 4)

			write(t, dir, store, after) // upgrade to the current schema, then one new write
			require.NoError(t, Request(dir))
			service := &Service{DataDir: dir, Store: store, Verifier: HelperVerifier{Dir: readers}, Now: time.Now}
			status, err := service.Status(ctx)
			require.NoError(t, err)
			require.Len(t, status.Snapshots, 1)
			require.True(t, status.Snapshots[0].Trusted, status.Snapshots[0].Problem)
			assert.Equal(t, schema, status.Snapshots[0].Schema)
			assert.Equal(t, tag, status.Snapshots[0].Reader)

			plan, err := service.Prepare(ctx, status.Snapshots[0].Name)
			require.NoError(t, err)
			assert.Equal(t, 1, plan.LostConversations)
			require.NoError(t, service.Confirm(ctx, plan.Token))

			version, err := database.InspectDatabase(ctx, filepath.Join(dir, dbName), key)
			require.NoError(t, err)
			assert.Equal(t, schema, version)
			read, err := HelperVerifier{Dir: readers}.Read(ctx, schema, dir, key)
			require.NoError(t, err)
			assert.Equal(t, original, read, "the old release reads the original records")
			kept, err := recordsOf(ctx, plan.PreservedPath, key)
			require.NoError(t, err)
			assert.Len(t, kept, 5, "the preserved copy holds the later write")

			// choosing to upgrade again works from the restored database
			require.NoError(t, service.ReUpgrade())
			write(t, dir, store)
			require.FileExists(t, plan.PreservedPath)
		})
	}
}

// 数据目录放在很小的文件系统上，写满后回退必须失败且原库不变。
func TestRollback_DiskFullChangesNothing(t *testing.T) {
	ctx := context.Background()
	small := requiredDir(t, "MEDMEMO_SMALL_FS")
	f := &fixture{dir: small, store: &keys{data: map[string][]byte{}}}
	write(t, f.dir, f.store, before)
	key, err := database.LoadKey(f.store)
	require.NoError(t, err)
	require.NoError(t, database.WriteSnapshot(ctx, filepath.Join(small, dbName), filepath.Join(small, dbName+".v23.bak"), key,
		database.Manifest{Kind: database.KindPreUpgrade, Completed: true}))
	service := &Service{DataDir: small, Store: f.store, Verifier: sameCode{}, Now: time.Now}
	plan, err := service.Prepare(ctx, dbName+".v23.bak")
	require.NoError(t, err)
	current := f.sum(t)
	filler, err := os.Create(filepath.Join(small, "filler"))
	require.NoError(t, err)
	for chunk := make([]byte, 4096); ; {
		if _, err := filler.Write(chunk); err != nil {
			break
		}
	}
	require.NoError(t, filler.Close())

	err = service.Confirm(ctx, plan.Token)

	assert.Error(t, err)
	assert.Equal(t, current, f.sum(t))
	assert.Empty(t, f.preserved(t))
}
