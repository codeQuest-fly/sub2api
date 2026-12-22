package repository

import (
	"context"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func requestDetailColumns() []string {
	return []string{
		"id", "kind", "created_at", "request_id", "platform", "model", "requested_model", "upstream_model",
		"inbound_endpoint", "upstream_endpoint", "request_type_value", "duration_ms", "first_token_ms",
		"status_code", "upstream_status_code", "error_id", "phase", "error_type", "severity", "message",
		"error_body_available", "user_id", "user_email", "api_key_id", "api_key_name", "api_key_deleted",
		"account_id", "account_name", "group_id", "group_name", "input_tokens", "output_tokens",
		"cache_creation_tokens", "cache_read_tokens", "cache_creation_5m_tokens", "cache_creation_1h_tokens",
		"image_output_tokens", "image_output_cost", "input_cost", "output_cost", "cache_creation_cost",
		"cache_read_cost", "total_cost", "actual_cost", "rate_multiplier", "billing_type", "billing_mode",
		"service_tier", "reasoning_effort", "image_count", "image_size", "image_input_size", "image_output_size",
		"image_size_source", "image_size_breakdown", "cache_ttl_overridden", "client_usage", "stream", "openai_ws_mode",
		"user_agent", "ip_address",
	}
}

func requestDetailRows(rows ...[]driver.Value) *sqlmock.Rows {
	result := sqlmock.NewRows(requestDetailColumns())
	for _, row := range rows {
		result.AddRow(row...)
	}
	return result
}

func successRequestDetailRow(at time.Time) []driver.Value {
	return []driver.Value{
		int64(1), "success", at, "req-1", "openai", "gpt-4o", "gpt-4o", "gpt-4o",
		"/v1/chat/completions", "/v1/chat/completions", int64(2), int64(1200), int64(120),
		nil, nil, nil, nil, nil, nil, nil,
		false, int64(42), "user@example.com", int64(7), "key-7", false,
		int64(9), "acct-9", int64(3), "group-3", int64(11), int64(22),
		int64(0), int64(0), int64(0), int64(0),
		int64(0), 0.0, 0.01, 0.02, 0.0,
		0.0, 0.03, 0.04, 1.0, int64(0), "token",
		"standard", nil, int64(0), nil, nil, nil,
		nil, "{}", false, `{"input_tokens":1,"output_tokens":22,"cache_creation_tokens":3,"cache_read_tokens":7,"cache_creation_5m_tokens":3,"cache_creation_1h_tokens":0}`, true, false,
		"ua", "127.0.0.1",
	}
}

func errorRequestDetailRow(at time.Time) []driver.Value {
	return []driver.Value{
		int64(2), "error", at, "req-err", "openai", "gpt-4o", "gpt-4o", "",
		"/v1/chat/completions", "", int64(1), int64(2500), int64(900),
		int64(502), int64(500), int64(8), "upstream", "bad_gateway", "high", "upstream failed",
		true, int64(42), "user@example.com", int64(7), "key-7", false,
		int64(9), "acct-9", int64(3), "group-3", int64(0), int64(0),
		int64(0), int64(0), int64(0), int64(0),
		int64(0), 0.0, 0.0, 0.0, 0.0,
		0.0, 0.0, 0.0, 1.0, int64(0), nil,
		nil, nil, int64(0), nil, nil, nil,
		nil, "{}", false, nil, false, false,
		"ua", "127.0.0.1",
	}
}

func TestOpsRepositoryListRequestDetailsSuccessOnly(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &opsRepository{db: db}

	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	userID := int64(42)
	filter := &service.OpsRequestDetailFilter{
		StartTime:            &start,
		EndTime:              &end,
		Kind:                 string(service.OpsRequestKindSuccess),
		UserID:               &userID,
		MatchDeletedKeyOwner: true,
	}

	mock.ExpectQuery(`usage_logs`).
		WithArgs(start, end, userID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	mock.ExpectQuery(`usage_logs`).
		WithArgs(start, end, userID, 50, 0).
		WillReturnRows(requestDetailRows(successRequestDetailRow(start.Add(time.Minute))))

	items, total, err := repo.ListRequestDetails(context.Background(), filter)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	require.Equal(t, service.OpsRequestKindSuccess, items[0].Kind)
	require.Equal(t, 11, items[0].InputTokens)
	require.Nil(t, items[0].StatusCode)
	require.NotNil(t, items[0].ClientUsage)
	require.Equal(t, 1, items[0].ClientUsage.InputTokens)
	require.Equal(t, 7, items[0].ClientUsage.CacheReadTokens)
	require.Equal(t, 3, items[0].ClientUsage.CacheCreationTokens)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestOpsRepositoryListRequestDetailsErrorOnly(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &opsRepository{db: db}

	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	filter := &service.OpsRequestDetailFilter{
		StartTime: &start,
		EndTime:   &end,
		Kind:      string(service.OpsRequestKindError),
		Sort:      "duration_desc",
	}

	mock.ExpectQuery(`ops_error_logs`).
		WithArgs(start, end).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	mock.ExpectQuery(`ORDER BY duration_ms DESC NULLS LAST, created_at DESC`).
		WithArgs(start, end, 50, 0).
		WillReturnRows(requestDetailRows(errorRequestDetailRow(start.Add(2 * time.Minute))))

	items, total, err := repo.ListRequestDetails(context.Background(), filter)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	require.Equal(t, service.OpsRequestKindError, items[0].Kind)
	require.Equal(t, int64(8), *items[0].ErrorID)
	require.Equal(t, 502, *items[0].StatusCode)
	require.Equal(t, "upstream failed", items[0].ErrorMessage)
	require.Nil(t, items[0].ClientUsage)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestOpsRepositoryListRequestDetailsAllUsesUnionAndQueryFilter(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &opsRepository{db: db}

	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	filter := &service.OpsRequestDetailFilter{
		StartTime: &start,
		EndTime:   &end,
		Kind:      "all",
		Query:     "req",
	}

	mock.ExpectQuery(`UNION ALL`).
		WithArgs(start, end, "%req%", "%req%", "%req%", "%req%", "%req%").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))
	mock.ExpectQuery(`UNION ALL`).
		WithArgs(start, end, "%req%", "%req%", "%req%", "%req%", "%req%", 50, 0).
		WillReturnRows(requestDetailRows())

	items, total, err := repo.ListRequestDetails(context.Background(), filter)
	require.NoError(t, err)
	require.Equal(t, int64(0), total)
	require.Empty(t, items)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestOpsRepositoryListRequestDetailsMatchDeletedKeyOwnerFilter(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &opsRepository{db: db}

	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	userID := int64(88)
	filter := &service.OpsRequestDetailFilter{
		StartTime:            &start,
		EndTime:              &end,
		Kind:                 "all",
		UserID:               &userID,
		MatchDeletedKeyOwner: true,
	}

	mock.ExpectQuery(`deleted_key_owner_user_id`).
		WithArgs(start, end, userID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))
	mock.ExpectQuery(`deleted_key_owner_user_id`).
		WithArgs(start, end, userID, 50, 0).
		WillReturnRows(requestDetailRows())

	_, _, err := repo.ListRequestDetails(context.Background(), filter)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestOpsRepositoryListRequestDetailsInvalidKind(t *testing.T) {
	db, _ := newSQLMock(t)
	repo := &opsRepository{db: db}

	_, _, err := repo.ListRequestDetails(context.Background(), &service.OpsRequestDetailFilter{
		Kind: "broken",
	})
	require.Error(t, err)
}
