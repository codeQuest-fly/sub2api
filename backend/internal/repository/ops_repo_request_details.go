package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *opsRepository) ListRequestDetails(ctx context.Context, filter *service.OpsRequestDetailFilter) ([]*service.OpsRequestDetail, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, fmt.Errorf("nil ops repository")
	}
	if filter == nil {
		filter = &service.OpsRequestDetailFilter{}
	}

	page, pageSize, startTime, endTime := filter.Normalize()
	offset := (page - 1) * pageSize

	kind := strings.TrimSpace(strings.ToLower(filter.Kind))
	switch kind {
	case "", "all":
		kind = "all"
	case string(service.OpsRequestKindSuccess), string(service.OpsRequestKindError):
	default:
		return nil, 0, fmt.Errorf("invalid kind")
	}

	conditions := make([]string, 0, 16)
	args := make([]any, 0, 24)

	// Placeholders $1/$2 reserved for time window inside the CTE.
	args = append(args, startTime.UTC(), endTime.UTC())

	addCondition := func(condition string, values ...any) {
		conditions = append(conditions, condition)
		args = append(args, values...)
	}

	if platform := strings.TrimSpace(strings.ToLower(filter.Platform)); platform != "" {
		addCondition(fmt.Sprintf("platform = $%d", len(args)+1), platform)
	}
	if filter.GroupID != nil && *filter.GroupID > 0 {
		addCondition(fmt.Sprintf("group_id = $%d", len(args)+1), *filter.GroupID)
	}

	if filter.UserID != nil && *filter.UserID > 0 {
		idx := len(args) + 1
		if filter.MatchDeletedKeyOwner {
			addCondition(fmt.Sprintf("(user_id = $%d OR deleted_key_owner_user_id = $%d)", idx, idx), *filter.UserID)
		} else {
			addCondition(fmt.Sprintf("user_id = $%d", idx), *filter.UserID)
		}
	}
	if filter.APIKeyID != nil && *filter.APIKeyID > 0 {
		addCondition(fmt.Sprintf("api_key_id = $%d", len(args)+1), *filter.APIKeyID)
	}
	if filter.AccountID != nil && *filter.AccountID > 0 {
		addCondition(fmt.Sprintf("account_id = $%d", len(args)+1), *filter.AccountID)
	}

	if model := strings.TrimSpace(filter.Model); model != "" {
		addCondition(fmt.Sprintf("model = $%d", len(args)+1), model)
	}
	if filter.RequestType != nil {
		addCondition(fmt.Sprintf("request_type_value = $%d", len(args)+1), int16(*filter.RequestType))
	}
	if requestID := strings.TrimSpace(filter.RequestID); requestID != "" {
		addCondition(fmt.Sprintf("request_id = $%d", len(args)+1), requestID)
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		startIdx := len(args) + 1
		addCondition(
			fmt.Sprintf("(LOWER(COALESCE(request_id,'')) LIKE $%d OR LOWER(COALESCE(model,'')) LIKE $%d OR LOWER(COALESCE(message,'')) LIKE $%d OR LOWER(COALESCE(api_key_name,'')) LIKE $%d OR LOWER(COALESCE(user_email,'')) LIKE $%d)",
				startIdx, startIdx+1, startIdx+2, startIdx+3, startIdx+4,
			),
			like, like, like, like, like,
		)
	}

	if filter.MinDurationMs != nil {
		addCondition(fmt.Sprintf("duration_ms >= $%d", len(args)+1), *filter.MinDurationMs)
	}
	if filter.MaxDurationMs != nil {
		addCondition(fmt.Sprintf("duration_ms <= $%d", len(args)+1), *filter.MaxDurationMs)
	}

	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + strings.Join(conditions, " AND ")
	}

	successBranch := `
  SELECT
    ul.id::BIGINT AS id,
    'success'::TEXT AS kind,
    ul.created_at AS created_at,
    ul.request_id AS request_id,
    COALESCE(NULLIF(g.platform, ''), NULLIF(a.platform, ''), '') AS platform,
    COALESCE(NULLIF(ul.requested_model, ''), ul.model, '') AS model,
    COALESCE(NULLIF(ul.requested_model, ''), ul.model, '') AS requested_model,
    COALESCE(ul.upstream_model, '') AS upstream_model,
    COALESCE(ul.inbound_endpoint, '') AS inbound_endpoint,
    COALESCE(ul.upstream_endpoint, '') AS upstream_endpoint,
    CASE
      WHEN COALESCE(ul.request_type, 0) <> 0 THEN ul.request_type
      WHEN COALESCE(ul.openai_ws_mode, false) THEN 3
      WHEN COALESCE(ul.stream, false) THEN 2
      ELSE 1
    END::INT AS request_type_value,
    ul.duration_ms AS duration_ms,
    ul.first_token_ms AS first_token_ms,
    NULL::INT AS status_code,
    NULL::INT AS upstream_status_code,
    NULL::BIGINT AS error_id,
    NULL::TEXT AS phase,
    NULL::TEXT AS error_type,
    NULL::TEXT AS severity,
    NULL::TEXT AS message,
    FALSE AS error_body_available,
    ul.user_id AS user_id,
    COALESCE(u.email, '') AS user_email,
    ul.api_key_id AS api_key_id,
    COALESCE(ak.name, '') AS api_key_name,
    COALESCE(ak.deleted_at IS NOT NULL, false) AS api_key_deleted,
    ul.account_id AS account_id,
    COALESCE(a.name, '') AS account_name,
    ul.group_id AS group_id,
    COALESCE(g.name, '') AS group_name,
    ul.input_tokens AS input_tokens,
    ul.output_tokens AS output_tokens,
    ul.cache_creation_tokens AS cache_creation_tokens,
    ul.cache_read_tokens AS cache_read_tokens,
    ul.cache_creation_5m_tokens AS cache_creation_5m_tokens,
    ul.cache_creation_1h_tokens AS cache_creation_1h_tokens,
    ul.image_output_tokens AS image_output_tokens,
    ul.image_output_cost::DOUBLE PRECISION AS image_output_cost,
    ul.input_cost::DOUBLE PRECISION AS input_cost,
    ul.output_cost::DOUBLE PRECISION AS output_cost,
    ul.cache_creation_cost::DOUBLE PRECISION AS cache_creation_cost,
    ul.cache_read_cost::DOUBLE PRECISION AS cache_read_cost,
    ul.total_cost::DOUBLE PRECISION AS total_cost,
    ul.actual_cost::DOUBLE PRECISION AS actual_cost,
    ul.rate_multiplier::DOUBLE PRECISION AS rate_multiplier,
    ul.billing_type::SMALLINT AS billing_type,
    ul.billing_mode AS billing_mode,
    ul.service_tier AS service_tier,
    ul.reasoning_effort AS reasoning_effort,
    ul.image_count AS image_count,
    ul.image_size AS image_size,
    ul.image_input_size AS image_input_size,
    ul.image_output_size AS image_output_size,
    ul.image_size_source AS image_size_source,
    COALESCE(ul.image_size_breakdown::TEXT, '{}') AS image_size_breakdown,
    ul.cache_ttl_overridden AS cache_ttl_overridden,
    ul.client_usage::TEXT AS client_usage,
    ul.stream AS stream,
    ul.openai_ws_mode AS openai_ws_mode,
    ul.user_agent AS user_agent,
    ul.ip_address::TEXT AS ip_address,
    NULL::BIGINT AS deleted_key_owner_user_id
  FROM usage_logs ul
  LEFT JOIN groups g ON g.id = ul.group_id
  LEFT JOIN accounts a ON a.id = ul.account_id
  LEFT JOIN users u ON u.id = ul.user_id
  LEFT JOIN api_keys ak ON ak.id = ul.api_key_id
  WHERE ul.created_at >= $1 AND ul.created_at < $2
`

	errorBranch := `
  SELECT
    o.id::BIGINT AS id,
    'error'::TEXT AS kind,
    o.created_at AS created_at,
    COALESCE(NULLIF(o.request_id,''), NULLIF(o.client_request_id,''), '') AS request_id,
    COALESCE(NULLIF(o.platform, ''), NULLIF(g.platform, ''), NULLIF(a.platform, ''), '') AS platform,
    COALESCE(NULLIF(o.requested_model, ''), NULLIF(o.model, ''), '') AS model,
    COALESCE(NULLIF(o.requested_model, ''), NULLIF(o.model, ''), '') AS requested_model,
    COALESCE(o.upstream_model, '') AS upstream_model,
    COALESCE(o.inbound_endpoint, '') AS inbound_endpoint,
    COALESCE(o.upstream_endpoint, '') AS upstream_endpoint,
    CASE
      WHEN COALESCE(o.request_type, 0) <> 0 THEN o.request_type
      WHEN COALESCE(o.stream, false) THEN 2
      ELSE 1
    END::INT AS request_type_value,
    o.duration_ms::INT AS duration_ms,
    CASE
      WHEN o.time_to_first_token_ms IS NULL THEN NULL
      WHEN o.time_to_first_token_ms > 2147483647 THEN 2147483647
      ELSE o.time_to_first_token_ms::INT
    END AS first_token_ms,
    o.status_code AS status_code,
    o.upstream_status_code AS upstream_status_code,
    o.id AS error_id,
    o.error_phase AS phase,
    o.error_type AS error_type,
    o.severity AS severity,
    o.error_message AS message,
    (
      COALESCE(NULLIF(o.error_body, ''), NULLIF(o.upstream_error_detail, ''), NULLIF(o.upstream_errors::TEXT, ''), '') <> ''
      AND COALESCE(o.upstream_errors::TEXT, '') <> '[]'
      AND COALESCE(o.upstream_errors::TEXT, '') <> 'null'
    ) AS error_body_available,
    o.user_id AS user_id,
    COALESCE(u.email, '') AS user_email,
    o.api_key_id AS api_key_id,
    COALESCE(NULLIF(ak.name, ''), NULLIF(o.deleted_key_name, ''), '') AS api_key_name,
    COALESCE(ak.deleted_at IS NOT NULL, false) OR COALESCE(o.deleted_key_name, '') <> '' AS api_key_deleted,
    o.account_id AS account_id,
    COALESCE(a.name, '') AS account_name,
    o.group_id AS group_id,
    COALESCE(g.name, '') AS group_name,
    0::INT AS input_tokens,
    0::INT AS output_tokens,
    0::INT AS cache_creation_tokens,
    0::INT AS cache_read_tokens,
    0::INT AS cache_creation_5m_tokens,
    0::INT AS cache_creation_1h_tokens,
    0::INT AS image_output_tokens,
    0::DOUBLE PRECISION AS image_output_cost,
    0::DOUBLE PRECISION AS input_cost,
    0::DOUBLE PRECISION AS output_cost,
    0::DOUBLE PRECISION AS cache_creation_cost,
    0::DOUBLE PRECISION AS cache_read_cost,
    0::DOUBLE PRECISION AS total_cost,
    0::DOUBLE PRECISION AS actual_cost,
    1::DOUBLE PRECISION AS rate_multiplier,
    0::SMALLINT AS billing_type,
    NULL::TEXT AS billing_mode,
    NULL::TEXT AS service_tier,
    NULL::TEXT AS reasoning_effort,
    0::INT AS image_count,
    NULL::TEXT AS image_size,
    NULL::TEXT AS image_input_size,
    NULL::TEXT AS image_output_size,
    NULL::TEXT AS image_size_source,
    '{}'::TEXT AS image_size_breakdown,
    FALSE AS cache_ttl_overridden,
    NULL::TEXT AS client_usage,
    o.stream AS stream,
    (COALESCE(o.request_type, 0) = 3) AS openai_ws_mode,
    o.user_agent AS user_agent,
    CASE WHEN o.client_ip IS NULL THEN NULL ELSE o.client_ip::TEXT END AS ip_address,
    o.deleted_key_owner_user_id AS deleted_key_owner_user_id
  FROM ops_error_logs o
  LEFT JOIN groups g ON g.id = o.group_id
  LEFT JOIN accounts a ON a.id = o.account_id
  LEFT JOIN users u ON u.id = o.user_id
  LEFT JOIN api_keys ak ON ak.id = o.api_key_id
  WHERE o.created_at >= $1 AND o.created_at < $2
    AND COALESCE(o.status_code, 0) >= 400
`

	branches := make([]string, 0, 2)
	if kind == "all" || kind == string(service.OpsRequestKindSuccess) {
		branches = append(branches, successBranch)
	}
	if kind == "all" || kind == string(service.OpsRequestKindError) {
		branches = append(branches, errorBranch)
	}
	cte := "WITH combined AS (\n" + strings.Join(branches, "\nUNION ALL\n") + "\n)\n"

	countQuery := fmt.Sprintf(`%s SELECT COUNT(1) FROM combined %s`, cte, where)
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		if err == sql.ErrNoRows {
			total = 0
		} else {
			return nil, 0, err
		}
	}

	sort := "ORDER BY created_at DESC"
	if filter != nil {
		switch strings.TrimSpace(strings.ToLower(filter.Sort)) {
		case "", "created_at_desc":
			// default
		case "duration_desc":
			sort = "ORDER BY duration_ms DESC NULLS LAST, created_at DESC"
		default:
			return nil, 0, fmt.Errorf("invalid sort")
		}
	}

	listQuery := fmt.Sprintf(`
%s
SELECT
  id,
  kind,
  created_at,
  request_id,
  platform,
  model,
  requested_model,
  upstream_model,
  inbound_endpoint,
  upstream_endpoint,
  request_type_value,
  duration_ms,
  first_token_ms,
  status_code,
  upstream_status_code,
  error_id,
  phase,
  error_type,
  severity,
  message,
  error_body_available,
  user_id,
  user_email,
  api_key_id,
  api_key_name,
  api_key_deleted,
  account_id,
  account_name,
  group_id,
  group_name,
  input_tokens,
  output_tokens,
  cache_creation_tokens,
  cache_read_tokens,
  cache_creation_5m_tokens,
  cache_creation_1h_tokens,
  image_output_tokens,
  image_output_cost,
  input_cost,
  output_cost,
  cache_creation_cost,
  cache_read_cost,
  total_cost,
  actual_cost,
  rate_multiplier,
  billing_type,
  billing_mode,
  service_tier,
  reasoning_effort,
  image_count,
  image_size,
  image_input_size,
  image_output_size,
  image_size_source,
  image_size_breakdown,
  cache_ttl_overridden,
  client_usage,
  stream,
  openai_ws_mode,
  user_agent,
  ip_address
FROM combined
%s
%s
LIMIT $%d OFFSET $%d
`, cte, where, sort, len(args)+1, len(args)+2)

	listArgs := append(append([]any{}, args...), pageSize, offset)
	rows, err := r.db.QueryContext(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	toIntPtr := func(v sql.NullInt64) *int {
		if !v.Valid {
			return nil
		}
		i := int(v.Int64)
		return &i
	}
	toInt64Ptr := func(v sql.NullInt64) *int64 {
		if !v.Valid {
			return nil
		}
		i := v.Int64
		return &i
	}

	out := make([]*service.OpsRequestDetail, 0, pageSize)
	for rows.Next() {
		var (
			id               int64
			kind             string
			createdAt        time.Time
			requestID        sql.NullString
			platform         sql.NullString
			model            sql.NullString
			requestedModel   sql.NullString
			upstreamModel    sql.NullString
			inboundEndpoint  sql.NullString
			upstreamEndpoint sql.NullString
			requestType      sql.NullInt64

			durationMs         sql.NullInt64
			firstTokenMs       sql.NullInt64
			statusCode         sql.NullInt64
			upstreamStatusCode sql.NullInt64
			errorID            sql.NullInt64

			phase              sql.NullString
			errorType          sql.NullString
			severity           sql.NullString
			message            sql.NullString
			errorBodyAvailable bool

			userID        sql.NullInt64
			userEmail     sql.NullString
			apiKeyID      sql.NullInt64
			apiKeyName    sql.NullString
			apiKeyDeleted bool
			accountID     sql.NullInt64
			accountName   sql.NullString
			groupID       sql.NullInt64
			groupName     sql.NullString

			inputTokens           sql.NullInt64
			outputTokens          sql.NullInt64
			cacheCreationTokens   sql.NullInt64
			cacheReadTokens       sql.NullInt64
			cacheCreation5mTokens sql.NullInt64
			cacheCreation1hTokens sql.NullInt64
			imageOutputTokens     sql.NullInt64
			imageOutputCost       sql.NullFloat64
			inputCost             sql.NullFloat64
			outputCost            sql.NullFloat64
			cacheCreationCost     sql.NullFloat64
			cacheReadCost         sql.NullFloat64
			totalCost             sql.NullFloat64
			actualCost            sql.NullFloat64
			rateMultiplier        sql.NullFloat64
			billingType           sql.NullInt64
			billingMode           sql.NullString
			serviceTier           sql.NullString
			reasoningEffort       sql.NullString
			imageCount            sql.NullInt64
			imageSize             sql.NullString
			imageInputSize        sql.NullString
			imageOutputSize       sql.NullString
			imageSizeSource       sql.NullString
			imageSizeBreakdown    sql.NullString
			cacheTTLOverridden    bool
			clientUsage           sql.NullString
			stream                bool
			openAIWSMode          bool
			userAgent             sql.NullString
			ipAddress             sql.NullString
		)

		if err := rows.Scan(
			&id,
			&kind,
			&createdAt,
			&requestID,
			&platform,
			&model,
			&requestedModel,
			&upstreamModel,
			&inboundEndpoint,
			&upstreamEndpoint,
			&requestType,
			&durationMs,
			&firstTokenMs,
			&statusCode,
			&upstreamStatusCode,
			&errorID,
			&phase,
			&errorType,
			&severity,
			&message,
			&errorBodyAvailable,
			&userID,
			&userEmail,
			&apiKeyID,
			&apiKeyName,
			&apiKeyDeleted,
			&accountID,
			&accountName,
			&groupID,
			&groupName,
			&inputTokens,
			&outputTokens,
			&cacheCreationTokens,
			&cacheReadTokens,
			&cacheCreation5mTokens,
			&cacheCreation1hTokens,
			&imageOutputTokens,
			&imageOutputCost,
			&inputCost,
			&outputCost,
			&cacheCreationCost,
			&cacheReadCost,
			&totalCost,
			&actualCost,
			&rateMultiplier,
			&billingType,
			&billingMode,
			&serviceTier,
			&reasoningEffort,
			&imageCount,
			&imageSize,
			&imageInputSize,
			&imageOutputSize,
			&imageSizeSource,
			&imageSizeBreakdown,
			&cacheTTLOverridden,
			&clientUsage,
			&stream,
			&openAIWSMode,
			&userAgent,
			&ipAddress,
		); err != nil {
			return nil, 0, err
		}

		requestTypeString := ""
		if requestType.Valid {
			requestTypeString = service.RequestTypeFromInt16(int16(requestType.Int64)).String()
		}
		item := &service.OpsRequestDetail{
			ID:               id,
			Kind:             service.OpsRequestKind(kind),
			CreatedAt:        createdAt,
			RequestID:        strings.TrimSpace(requestID.String),
			Platform:         strings.TrimSpace(platform.String),
			Model:            strings.TrimSpace(model.String),
			RequestedModel:   strings.TrimSpace(requestedModel.String),
			UpstreamModel:    strings.TrimSpace(upstreamModel.String),
			InboundEndpoint:  strings.TrimSpace(inboundEndpoint.String),
			UpstreamEndpoint: strings.TrimSpace(upstreamEndpoint.String),
			RequestType:      requestTypeString,

			DurationMs:         toIntPtr(durationMs),
			FirstTokenMs:       toIntPtr(firstTokenMs),
			StatusCode:         toIntPtr(statusCode),
			UpstreamStatusCode: toIntPtr(upstreamStatusCode),
			ErrorID:            toInt64Ptr(errorID),
			Phase:              phase.String,
			Type:               errorType.String,
			Severity:           severity.String,
			Message:            message.String,
			ErrorMessage:       message.String,
			ErrorCategory:      service.MapUserErrorCategory(phase.String, errorType.String),
			ErrorBodyAvailable: errorBodyAvailable,

			UserID:        toInt64Ptr(userID),
			UserEmail:     strings.TrimSpace(userEmail.String),
			APIKeyID:      toInt64Ptr(apiKeyID),
			APIKeyName:    strings.TrimSpace(apiKeyName.String),
			APIKeyDeleted: apiKeyDeleted,
			AccountID:     toInt64Ptr(accountID),
			AccountName:   strings.TrimSpace(accountName.String),
			GroupID:       toInt64Ptr(groupID),
			GroupName:     strings.TrimSpace(groupName.String),

			InputTokens:           int(inputTokens.Int64),
			OutputTokens:          int(outputTokens.Int64),
			CacheCreationTokens:   int(cacheCreationTokens.Int64),
			CacheReadTokens:       int(cacheReadTokens.Int64),
			CacheCreation5mTokens: int(cacheCreation5mTokens.Int64),
			CacheCreation1hTokens: int(cacheCreation1hTokens.Int64),
			ImageOutputTokens:     int(imageOutputTokens.Int64),
			ImageOutputCost:       imageOutputCost.Float64,
			InputCost:             inputCost.Float64,
			OutputCost:            outputCost.Float64,
			CacheCreationCost:     cacheCreationCost.Float64,
			CacheReadCost:         cacheReadCost.Float64,
			TotalCost:             totalCost.Float64,
			ActualCost:            actualCost.Float64,
			RateMultiplier:        rateMultiplier.Float64,
			BillingType:           int8(billingType.Int64),
			BillingMode:           nullStringPtr(billingMode),
			ServiceTier:           nullStringPtr(serviceTier),
			ReasoningEffort:       nullStringPtr(reasoningEffort),
			ImageCount:            int(imageCount.Int64),
			ImageSize:             nullStringPtr(imageSize),
			ImageInputSize:        nullStringPtr(imageInputSize),
			ImageOutputSize:       nullStringPtr(imageOutputSize),
			ImageSizeSource:       nullStringPtr(imageSizeSource),
			CacheTTLOverridden:    cacheTTLOverridden,
			ClientUsage:           clientUsageFromNullJSON(clientUsage),

			Stream:       stream,
			OpenAIWSMode: openAIWSMode,
			UserAgent:    nullStringPtr(userAgent),
			IPAddress:    nullStringPtr(ipAddress),
		}
		if raw := strings.TrimSpace(imageSizeBreakdown.String); raw != "" && raw != "null" {
			var parsed map[string]int
			if err := json.Unmarshal([]byte(raw), &parsed); err == nil && len(parsed) > 0 {
				item.ImageSizeBreakdown = parsed
			}
		}

		if item.Platform == "" {
			item.Platform = "unknown"
		}
		if item.Model == "" {
			item.Model = item.RequestedModel
		}

		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return out, total, nil
}

func nullStringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := strings.TrimSpace(v.String)
	if s == "" {
		return nil
	}
	return &s
}
