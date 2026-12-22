//go:build unit

package repository

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestPrepareUsageLogInsert_ClientUsageArgWiring pins client_usage as the arg
// immediately before created_at, typed jsonb.
func TestPrepareUsageLogInsert_ClientUsageArgWiring(t *testing.T) {
	log := newSessionIDUsageLog(nil)
	log.ClientUsage = &service.UsageLogClientUsage{
		InputTokens:           1,
		OutputTokens:          5,
		CacheCreationTokens:   3,
		CacheReadTokens:       6,
		CacheCreation1hTokens: 3,
	}
	prepared := prepareUsageLogInsert(log)

	require.Equal(t, "jsonb", usageLogInsertArgTypes[len(usageLogInsertArgTypes)-2])
	arg, ok := prepared.args[len(prepared.args)-2].(string)
	require.True(t, ok, "client_usage arg should be a JSON string, got %T", prepared.args[len(prepared.args)-2])

	got := clientUsageFromNullJSON(sql.NullString{String: arg, Valid: true})
	require.Equal(t, log.ClientUsage, got)
}

func TestPrepareUsageLogInsert_ClientUsageNullWhenAbsent(t *testing.T) {
	prepared := prepareUsageLogInsert(newSessionIDUsageLog(nil))
	require.Nil(t, prepared.args[len(prepared.args)-2], "absent client usage must be SQL NULL")
	require.Nil(t, clientUsageFromNullJSON(sql.NullString{}))
}

func TestUsageLogInsertQueries_IncludeClientUsage(t *testing.T) {
	require.Contains(t, usageLogSelectColumns, "client_usage")

	log := newSessionIDUsageLog(nil)
	prepared := prepareUsageLogInsert(log)
	key := usageLogBatchKey(log.RequestID, log.APIKeyID)

	batchQuery, _ := buildUsageLogBatchInsertQuery([]string{key},
		map[string]usageLogInsertPrepared{key: prepared})
	require.GreaterOrEqual(t, strings.Count(batchQuery, "client_usage"), 3)

	bestEffortQuery, bestEffortArgs := buildUsageLogBestEffortInsertQuery([]usageLogInsertPrepared{prepared})
	require.GreaterOrEqual(t, strings.Count(bestEffortQuery, "client_usage"), 3)
	require.Len(t, bestEffortArgs, len(prepared.args))
}
