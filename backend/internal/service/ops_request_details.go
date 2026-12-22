package service

import (
	"context"
	"time"
)

type OpsRequestKind string

const (
	OpsRequestKindSuccess OpsRequestKind = "success"
	OpsRequestKindError   OpsRequestKind = "error"
)

// OpsRequestDetail is a request-level view across success (usage_logs) and error (ops_error_logs).
// It powers "request drilldown" UIs without exposing full request bodies for successful requests.
type OpsRequestDetail struct {
	ID        int64          `json:"id"`
	Kind      OpsRequestKind `json:"kind"`
	CreatedAt time.Time      `json:"created_at"`
	RequestID string         `json:"request_id"`

	Platform string `json:"platform,omitempty"`
	Model    string `json:"model,omitempty"`
	// RequestedModel is the client-requested model, and UpstreamModel is the
	// final provider model after mapping. Model remains the display default.
	RequestedModel string `json:"requested_model,omitempty"`
	UpstreamModel  string `json:"upstream_model,omitempty"`

	InboundEndpoint  string `json:"inbound_endpoint,omitempty"`
	UpstreamEndpoint string `json:"upstream_endpoint,omitempty"`
	RequestType      string `json:"request_type,omitempty"`

	DurationMs         *int `json:"duration_ms,omitempty"`
	FirstTokenMs       *int `json:"first_token_ms,omitempty"`
	StatusCode         *int `json:"status_code,omitempty"`
	UpstreamStatusCode *int `json:"upstream_status_code,omitempty"`

	// When Kind == "error", ErrorID links to /admin/ops/errors/:id.
	ErrorID *int64 `json:"error_id,omitempty"`

	Phase              string `json:"phase,omitempty"`
	Type               string `json:"error_type,omitempty"`
	Severity           string `json:"severity,omitempty"`
	Message            string `json:"message,omitempty"`
	ErrorMessage       string `json:"error_message,omitempty"`
	ErrorCategory      string `json:"error_category,omitempty"`
	ErrorBodyAvailable bool   `json:"error_body_available,omitempty"`

	UserID        *int64 `json:"user_id,omitempty"`
	UserEmail     string `json:"user_email,omitempty"`
	APIKeyID      *int64 `json:"api_key_id,omitempty"`
	APIKeyName    string `json:"api_key_name,omitempty"`
	APIKeyDeleted bool   `json:"api_key_deleted,omitempty"`
	AccountID     *int64 `json:"account_id,omitempty"`
	AccountName   string `json:"account_name,omitempty"`
	GroupID       *int64 `json:"group_id,omitempty"`
	GroupName     string `json:"group_name,omitempty"`

	InputTokens           int     `json:"input_tokens"`
	OutputTokens          int     `json:"output_tokens"`
	CacheCreationTokens   int     `json:"cache_creation_tokens"`
	CacheReadTokens       int     `json:"cache_read_tokens"`
	CacheCreation5mTokens int     `json:"cache_creation_5m_tokens"`
	CacheCreation1hTokens int     `json:"cache_creation_1h_tokens"`
	ImageOutputTokens     int     `json:"image_output_tokens"`
	ImageOutputCost       float64 `json:"image_output_cost"`

	InputCost         float64 `json:"input_cost"`
	OutputCost        float64 `json:"output_cost"`
	CacheCreationCost float64 `json:"cache_creation_cost"`
	CacheReadCost     float64 `json:"cache_read_cost"`
	TotalCost         float64 `json:"total_cost"`
	ActualCost        float64 `json:"actual_cost"`
	RateMultiplier    float64 `json:"rate_multiplier"`
	BillingType       int8    `json:"billing_type"`
	BillingMode       *string `json:"billing_mode,omitempty"`
	ServiceTier       *string `json:"service_tier,omitempty"`
	ReasoningEffort   *string `json:"reasoning_effort,omitempty"`

	ImageCount         int            `json:"image_count"`
	ImageSize          *string        `json:"image_size,omitempty"`
	ImageInputSize     *string        `json:"image_input_size,omitempty"`
	ImageOutputSize    *string        `json:"image_output_size,omitempty"`
	ImageSizeSource    *string        `json:"image_size_source,omitempty"`
	ImageSizeBreakdown map[string]int `json:"image_size_breakdown,omitempty"`

	CacheTTLOverridden bool    `json:"cache_ttl_overridden"`
	Stream             bool    `json:"stream"`
	OpenAIWSMode       bool    `json:"openai_ws_mode"`
	UserAgent          *string `json:"user_agent,omitempty"`
	IPAddress          *string `json:"ip_address,omitempty"`

	// ClientUsage 是"用量规整"后返回给客户端的 usage；未改写时省略。
	ClientUsage *UsageLogClientUsage `json:"client_usage,omitempty"`
}

type OpsRequestDetailFilter struct {
	StartTime *time.Time
	EndTime   *time.Time

	// kind: success|error|all
	Kind string

	Platform string
	GroupID  *int64

	UserID    *int64
	APIKeyID  *int64
	AccountID *int64

	Model                string
	RequestID            string
	Query                string
	RequestType          *int16
	MatchDeletedKeyOwner bool

	MinDurationMs *int
	MaxDurationMs *int

	// Sort: created_at_desc (default) or duration_desc.
	Sort string

	Page     int
	PageSize int
}

func (f *OpsRequestDetailFilter) Normalize() (page, pageSize int, startTime, endTime time.Time) {
	page = 1
	pageSize = 50
	endTime = time.Now()
	startTime = endTime.Add(-1 * time.Hour)

	if f == nil {
		return page, pageSize, startTime, endTime
	}

	if f.Page > 0 {
		page = f.Page
	}
	if f.PageSize > 0 {
		pageSize = f.PageSize
	}
	if pageSize > 100 {
		pageSize = 100
	}

	if f.EndTime != nil {
		endTime = *f.EndTime
	}
	if f.StartTime != nil {
		startTime = *f.StartTime
	} else if f.EndTime != nil {
		startTime = endTime.Add(-1 * time.Hour)
	}

	if startTime.After(endTime) {
		startTime, endTime = endTime, startTime
	}

	return page, pageSize, startTime, endTime
}

type OpsRequestDetailList struct {
	Items    []*OpsRequestDetail `json:"items"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}

func (s *OpsService) ListRequestDetails(ctx context.Context, filter *OpsRequestDetailFilter) (*OpsRequestDetailList, error) {
	if err := s.RequireMonitoringEnabled(ctx); err != nil {
		return nil, err
	}
	if s.opsRepo == nil {
		return &OpsRequestDetailList{
			Items:    []*OpsRequestDetail{},
			Total:    0,
			Page:     1,
			PageSize: 50,
		}, nil
	}

	page, pageSize, startTime, endTime := filter.Normalize()
	filterCopy := &OpsRequestDetailFilter{}
	if filter != nil {
		*filterCopy = *filter
	}
	filterCopy.Page = page
	filterCopy.PageSize = pageSize
	filterCopy.StartTime = &startTime
	filterCopy.EndTime = &endTime

	items, total, err := s.opsRepo.ListRequestDetails(ctx, filterCopy)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*OpsRequestDetail{}
	}

	return &OpsRequestDetailList{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}
