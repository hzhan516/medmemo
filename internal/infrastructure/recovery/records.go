package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hzhan516/medmemo/internal/infrastructure/database"
)

// 每条记录的摘要以类型开头。查询口径必须与 scripts/readback/main.go.txt 一致
var recordQueries = []struct{ kind, query string }{
	{"c", `SELECT id, title FROM conversations WHERE deleted_at IS NULL`},
	{"m", `SELECT id, conversation_id, role, content FROM messages WHERE deleted_at IS NULL
		AND conversation_id IN (SELECT id FROM conversations WHERE deleted_at IS NULL)`},
	{"f", `SELECT fact_id, subject, predicate, object, status FROM extracted_facts
		WHERE status IN ('pending', 'approved', 'rejected')`},
}

// recordsOf 读出库中关键记录的摘要。明文只在内存中停留。
func recordsOf(ctx context.Context, path string, key []byte) (records []string, err error) {
	db, err := database.OpenEncrypted(path, key)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	for _, q := range recordQueries {
		rows, err := db.QueryContext(ctx, q.query)
		if err != nil {
			return nil, fmt.Errorf("failed to read records: %w", err)
		}
		columns, err := rows.Columns()
		if err != nil {
			return nil, errors.Join(fmt.Errorf("failed to read columns: %w", err), rows.Close())
		}
		for rows.Next() {
			values := make([]string, len(columns))
			targets := make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			if err := rows.Scan(targets...); err != nil {
				return nil, errors.Join(fmt.Errorf("failed to read record: %w", err), rows.Close())
			}
			records = append(records, digest(q.kind, values...))
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, fmt.Errorf("failed to read records: %w", err)
		}
	}
	slices.Sort(records)
	return records, nil
}

func digest(kind string, fields ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(fields, "\x1f")))
	return kind + ":" + hex.EncodeToString(sum[:])
}

// missingFrom 统计 current 中有而 older 中没有的记录数，按类型分开。
func missingFrom(current, older []string) map[string]int {
	seen := map[string]int{}
	for _, r := range older {
		seen[r]++
	}
	missing := map[string]int{}
	for _, r := range current {
		if seen[r] > 0 {
			seen[r]--
			continue
		}
		missing[r[:1]]++
	}
	return missing
}
