package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/google/uuid"
)

const (
	gatewayDebugCaptureBaseDir        = "data/gateway-debug"
	gatewayDebugRequestFile           = "request.body"
	gatewayDebugResponseFile          = "response.body"
	gatewayDebugMetaFile              = "meta.json"
	gatewayDebugDefaultMaxBodyBytes   = int64(64 * 1024 * 1024)
	gatewayDebugDefaultMaxTotalBytes  = int64(1024 * 1024 * 1024)
	gatewayDebugDefaultRetention      = 24 * time.Hour
	gatewayDebugDefaultCleanupEvery   = 10 * time.Minute
	gatewayDebugCaptureStateRunning   = "in_progress"
	gatewayDebugCaptureStateComplete  = "complete"
	gatewayDebugCaptureStatePartial   = "partial"
	gatewayDebugCaptureStateTruncated = "truncated"
)

type GatewayDebugCaptureService struct {
	settingService  *SettingService
	enabledResolver func(context.Context) bool
	baseDir         string
	maxBodyBytes    int64
	maxTotalBytes   int64
	retention       time.Duration
	cleanupEvery    time.Duration

	scopesMu sync.RWMutex
	scopes   map[gatewayDebugScopeKey]*GatewayDebugCaptureSession

	storageMu  sync.Mutex
	activeDirs sync.Map
	stopOnce   sync.Once
	stopCh     chan struct{}
}

type gatewayDebugScopeKey struct {
	requestID string
	accountID int64
}

// GatewayDebugCaptureStartInput describes the selected gateway account. The
// actual upstream method, URL, headers, and body are captured later in HTTPUpstream.
type GatewayDebugCaptureStartInput struct {
	APIKey   *APIKey
	Account  *Account
	Endpoint string
	Method   string
	Path     string
	Model    string
	Stream   bool
	Body     []byte
	Headers  map[string][]string
}

// GatewayDebugCaptureSession is a short-lived gateway request scope. Each
// actual HTTP upstream attempt inside the scope gets its own capture directory.
type GatewayDebugCaptureSession struct {
	service *GatewayDebugCaptureService
	key     gatewayDebugScopeKey
	input   GatewayDebugCaptureStartInput
	ctx     context.Context
	attempt atomic.Int64
	stop    func() bool
	once    sync.Once
}

type GatewayDebugCaptureMeta struct {
	ID                    string            `json:"id"`
	StartedAt             time.Time         `json:"started_at"`
	FinishedAt            *time.Time        `json:"finished_at,omitempty"`
	DurationMs            int64             `json:"duration_ms,omitempty"`
	RequestID             string            `json:"request_id,omitempty"`
	ClientRequestID       string            `json:"client_request_id,omitempty"`
	Attempt               int64             `json:"attempt"`
	Method                string            `json:"method,omitempty"`
	UpstreamURL           string            `json:"upstream_url,omitempty"`
	Path                  string            `json:"path,omitempty"`
	Endpoint              string            `json:"endpoint,omitempty"`
	Model                 string            `json:"model,omitempty"`
	Stream                bool              `json:"stream"`
	Platform              string            `json:"platform,omitempty"`
	AccountType           string            `json:"account_type,omitempty"`
	AccountID             int64             `json:"account_id,omitempty"`
	AccountName           string            `json:"account_name,omitempty"`
	APIKeyID              int64             `json:"api_key_id,omitempty"`
	APIKeyName            string            `json:"api_key_name,omitempty"`
	UserID                int64             `json:"user_id,omitempty"`
	GroupID               *int64            `json:"group_id,omitempty"`
	Status                int               `json:"status,omitempty"`
	CaptureState          string            `json:"capture_state"`
	RequestHeaders        map[string]string `json:"request_headers,omitempty"`
	ResponseHeaders       map[string]string `json:"response_headers,omitempty"`
	RequestBytes          int64             `json:"request_bytes"`
	RequestCapturedBytes  int64             `json:"request_captured_bytes"`
	ResponseBytes         int64             `json:"response_bytes"`
	ResponseCapturedBytes int64             `json:"response_captured_bytes"`
	RequestComplete       bool              `json:"request_complete"`
	ResponseComplete      bool              `json:"response_complete"`
	RequestTruncated      bool              `json:"request_truncated"`
	ResponseTruncated     bool              `json:"response_truncated"`
	RequestContentType    string            `json:"request_content_type,omitempty"`
	ResponseContentType   string            `json:"response_content_type,omitempty"`
	RequestFile           string            `json:"request_file"`
	ResponseFile          string            `json:"response_file"`
	MetaFile              string            `json:"meta_file"`
	Error                 string            `json:"error,omitempty"`
}

type GatewayDebugCaptureSummary struct {
	ID                    string     `json:"id"`
	StartedAt             time.Time  `json:"started_at"`
	FinishedAt            *time.Time `json:"finished_at,omitempty"`
	DurationMs            int64      `json:"duration_ms,omitempty"`
	Attempt               int64      `json:"attempt"`
	Method                string     `json:"method,omitempty"`
	UpstreamURL           string     `json:"upstream_url,omitempty"`
	Path                  string     `json:"path,omitempty"`
	Endpoint              string     `json:"endpoint,omitempty"`
	Model                 string     `json:"model,omitempty"`
	Stream                bool       `json:"stream"`
	Platform              string     `json:"platform,omitempty"`
	AccountType           string     `json:"account_type,omitempty"`
	AccountID             int64      `json:"account_id,omitempty"`
	AccountName           string     `json:"account_name,omitempty"`
	APIKeyID              int64      `json:"api_key_id,omitempty"`
	APIKeyName            string     `json:"api_key_name,omitempty"`
	UserID                int64      `json:"user_id,omitempty"`
	GroupID               *int64     `json:"group_id,omitempty"`
	Status                int        `json:"status,omitempty"`
	CaptureState          string     `json:"capture_state"`
	RequestBytes          int64      `json:"request_bytes"`
	RequestCapturedBytes  int64      `json:"request_captured_bytes"`
	ResponseBytes         int64      `json:"response_bytes"`
	ResponseCapturedBytes int64      `json:"response_captured_bytes"`
	RequestTruncated      bool       `json:"request_truncated"`
	ResponseTruncated     bool       `json:"response_truncated"`
	RequestID             string     `json:"request_id,omitempty"`
	ClientRequestID       string     `json:"client_request_id,omitempty"`
	Error                 string     `json:"error,omitempty"`
}

type GatewayDebugCaptureAttempt struct {
	service      *GatewayDebugCaptureService
	dir          string
	metaPath     string
	requestPath  string
	responsePath string
	maxBodyBytes int64

	mu               sync.Mutex
	meta             GatewayDebugCaptureMeta
	requestFile      *os.File
	responseFile     *os.File
	requestExpected  int64
	responseExpected int64
	requestClosed    bool
	responseClosed   bool
	captureErr       error
	finishOnce       sync.Once
}

func NewGatewayDebugCaptureService(settingService *SettingService, cfg *config.Config) *GatewayDebugCaptureService {
	baseDir := gatewayDebugCaptureBaseDir
	maxBodyBytes := gatewayDebugDefaultMaxBodyBytes
	maxTotalBytes := gatewayDebugDefaultMaxTotalBytes
	retention := gatewayDebugDefaultRetention
	cleanupEvery := gatewayDebugDefaultCleanupEvery
	if cfg != nil {
		debugCfg := cfg.Gateway.DebugCapture
		if strings.TrimSpace(debugCfg.BaseDir) != "" {
			baseDir = strings.TrimSpace(debugCfg.BaseDir)
		}
		if debugCfg.MaxBodyBytes > 0 {
			maxBodyBytes = debugCfg.MaxBodyBytes
		}
		if debugCfg.MaxTotalBytes > 0 {
			maxTotalBytes = debugCfg.MaxTotalBytes
		}
		if debugCfg.RetentionHours > 0 {
			retention = time.Duration(debugCfg.RetentionHours) * time.Hour
		}
		if debugCfg.CleanupIntervalMinutes > 0 {
			cleanupEvery = time.Duration(debugCfg.CleanupIntervalMinutes) * time.Minute
		}
	}
	s := &GatewayDebugCaptureService{
		settingService: settingService,
		enabledResolver: func(ctx context.Context) bool {
			if settingService == nil {
				return false
			}
			return settingService.IsGatewayDebugCaptureEnabled(ctx)
		},
		baseDir:       baseDir,
		maxBodyBytes:  maxBodyBytes,
		maxTotalBytes: maxTotalBytes,
		retention:     retention,
		cleanupEvery:  cleanupEvery,
		scopes:        make(map[gatewayDebugScopeKey]*GatewayDebugCaptureSession),
		stopCh:        make(chan struct{}),
	}
	if err := s.Cleanup(); err != nil {
		slog.Warn("gateway debug capture startup cleanup failed", "error", err)
	}
	go s.cleanupLoop()
	return s
}

// Close stops the cleanup loop. The process-wide instance normally lives until shutdown.
func (s *GatewayDebugCaptureService) Close() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() { close(s.stopCh) })
}

func (s *GatewayDebugCaptureService) cleanupLoop() {
	if s == nil || s.cleanupEvery <= 0 {
		return
	}
	ticker := time.NewTicker(s.cleanupEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := s.Cleanup(); err != nil {
				slog.Warn("gateway debug capture cleanup failed", "error", err)
			}
		case <-s.stopCh:
			return
		}
	}
}

// Start registers an account-scoped gateway request. It does not write request
// data; the unified upstream transport does that after all request rewrites.
func (s *GatewayDebugCaptureService) Start(ctx context.Context, input GatewayDebugCaptureStartInput) (*GatewayDebugCaptureSession, error) {
	if s == nil || input.Account == nil || input.APIKey == nil {
		return nil, nil
	}
	if s.enabledResolver == nil || !s.enabledResolver(ctx) || !input.Account.IsGatewayDebugEnabled() {
		return nil, nil
	}
	requestID := gatewayDebugCorrelationID(ctx)
	if requestID == "" {
		return nil, nil
	}
	key := gatewayDebugScopeKey{requestID: requestID, accountID: input.Account.ID}
	session := &GatewayDebugCaptureSession{service: s, key: key, input: input, ctx: ctx}
	s.scopesMu.Lock()
	previous := s.scopes[key]
	s.scopes[key] = session
	s.scopesMu.Unlock()
	if previous != nil {
		previous.Close()
	}
	session.stop = context.AfterFunc(ctx, session.Close)
	return session, nil
}

func (s *GatewayDebugCaptureSession) Finish(_ int, _ error) {
	s.Close()
}

func (s *GatewayDebugCaptureSession) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.stop != nil {
			s.stop()
		}
		if s.service != nil {
			s.service.scopesMu.Lock()
			if s.service.scopes[s.key] == s {
				delete(s.service.scopes, s.key)
			}
			s.service.scopesMu.Unlock()
		}
	})
}

func gatewayDebugCorrelationID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if value, _ := ctx.Value(ctxkey.ClientRequestID).(string); strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	if value, _ := ctx.Value(ctxkey.RequestID).(string); strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return ""
}

// StartUpstreamAttempt starts one capture for one actual HTTP request. It is a
// no-op outside a currently registered gateway account scope.
func (s *GatewayDebugCaptureService) StartUpstreamAttempt(ctx context.Context, accountID int64, req *http.Request) *GatewayDebugCaptureAttempt {
	if s == nil || req == nil {
		return nil
	}
	key := gatewayDebugScopeKey{requestID: gatewayDebugCorrelationID(ctx), accountID: accountID}
	if key.requestID == "" {
		return nil
	}
	s.scopesMu.RLock()
	scope := s.scopes[key]
	s.scopesMu.RUnlock()
	if scope == nil {
		return nil
	}
	attempt, err := s.beginAttempt(scope, req)
	if err != nil {
		slog.Warn("gateway debug capture attempt start failed", "account_id", accountID, "error", err)
		return nil
	}
	attempt.WrapRequest(req)
	return attempt
}

func (s *GatewayDebugCaptureService) beginAttempt(scope *GatewayDebugCaptureSession, req *http.Request) (*GatewayDebugCaptureAttempt, error) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if err := os.MkdirAll(s.baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create gateway debug base dir: %w", err)
	}
	_ = os.Chmod(s.baseDir, 0o700)
	if s.maxTotalBytes > 0 {
		total, err := directorySize(s.baseDir)
		if err != nil {
			return nil, err
		}
		if total >= s.maxTotalBytes {
			return nil, fmt.Errorf("gateway debug capture quota reached")
		}
	}

	now := time.Now().UTC()
	id := now.Format("20060102T150405.000000000Z") + "_" + uuid.NewString()
	dir := filepath.Join(s.baseDir, id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create gateway debug capture dir: %w", err)
	}
	requestPath := filepath.Join(dir, gatewayDebugRequestFile)
	responsePath := filepath.Join(dir, gatewayDebugResponseFile)
	metaPath := filepath.Join(dir, gatewayDebugMetaFile)
	requestFile, err := os.OpenFile(requestPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	responseFile, err := os.OpenFile(responsePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = requestFile.Close()
		_ = os.RemoveAll(dir)
		return nil, err
	}

	input := scope.input
	requestID, _ := scope.ctx.Value(ctxkey.RequestID).(string)
	clientRequestID, _ := scope.ctx.Value(ctxkey.ClientRequestID).(string)
	attemptNumber := scope.attempt.Add(1)
	meta := GatewayDebugCaptureMeta{
		ID:                 id,
		StartedAt:          now,
		RequestID:          strings.TrimSpace(requestID),
		ClientRequestID:    strings.TrimSpace(clientRequestID),
		Attempt:            attemptNumber,
		Method:             strings.TrimSpace(req.Method),
		UpstreamURL:        sanitizeDebugURL(req.URL),
		Path:               strings.TrimSpace(input.Path),
		Endpoint:           strings.TrimSpace(input.Endpoint),
		Model:              strings.TrimSpace(input.Model),
		Stream:             input.Stream,
		Platform:           strings.TrimSpace(input.Account.Platform),
		AccountType:        strings.TrimSpace(input.Account.Type),
		AccountID:          input.Account.ID,
		AccountName:        input.Account.Name,
		APIKeyID:           input.APIKey.ID,
		APIKeyName:         input.APIKey.Name,
		UserID:             input.APIKey.UserID,
		GroupID:            input.APIKey.GroupID,
		CaptureState:       gatewayDebugCaptureStateRunning,
		RequestHeaders:     sanitizeDebugHeaders(req.Header),
		RequestContentType: strings.TrimSpace(req.Header.Get("Content-Type")),
		RequestFile:        gatewayDebugRequestFile,
		ResponseFile:       gatewayDebugResponseFile,
		MetaFile:           gatewayDebugMetaFile,
	}
	attempt := &GatewayDebugCaptureAttempt{
		service:          s,
		dir:              dir,
		metaPath:         metaPath,
		requestPath:      requestPath,
		responsePath:     responsePath,
		maxBodyBytes:     s.maxBodyBytes,
		meta:             meta,
		requestFile:      requestFile,
		responseFile:     responseFile,
		requestExpected:  req.ContentLength,
		responseExpected: -1,
	}
	s.activeDirs.Store(dir, struct{}{})
	if err := attempt.writeMetaLocked(); err != nil {
		s.activeDirs.Delete(dir)
		_ = requestFile.Close()
		_ = responseFile.Close()
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return attempt, nil
}

func (a *GatewayDebugCaptureAttempt) WrapRequest(req *http.Request) {
	if a == nil || req == nil {
		return
	}
	if req.Body == nil {
		a.finishRequest(true, nil)
		return
	}
	req.Body = &gatewayDebugRequestBody{ReadCloser: req.Body, attempt: a}
}

func (a *GatewayDebugCaptureAttempt) WrapResponse(resp *http.Response) {
	if a == nil {
		return
	}
	a.mu.Lock()
	if resp != nil {
		a.meta.Status = resp.StatusCode
		a.meta.ResponseHeaders = sanitizeDebugHeaders(resp.Header)
		a.meta.ResponseContentType = strings.TrimSpace(resp.Header.Get("Content-Type"))
		a.responseExpected = resp.ContentLength
	}
	if err := a.writeMetaLocked(); err != nil {
		a.setCaptureErrorLocked(err)
	}
	a.mu.Unlock()
	if resp == nil || resp.Body == nil {
		a.mu.Lock()
		a.meta.ResponseComplete = true
		a.responseClosed = true
		a.mu.Unlock()
		a.Finish(nil)
		return
	}
	resp.Body = &gatewayDebugResponseBody{ReadCloser: resp.Body, attempt: a}
}

func (a *GatewayDebugCaptureAttempt) Finish(err error) {
	if a == nil {
		return
	}
	a.finishOnce.Do(func() {
		a.mu.Lock()
		if err != nil {
			a.setCaptureErrorLocked(err)
		}
		if !a.requestClosed {
			a.finishRequestLocked(false, nil)
		}
		if !a.responseClosed {
			a.responseClosed = true
		}
		now := time.Now().UTC()
		a.meta.FinishedAt = &now
		a.meta.DurationMs = now.Sub(a.meta.StartedAt).Milliseconds()
		switch {
		case a.meta.RequestTruncated || a.meta.ResponseTruncated:
			a.meta.CaptureState = gatewayDebugCaptureStateTruncated
		case a.meta.RequestComplete && a.meta.ResponseComplete && a.captureErr == nil:
			a.meta.CaptureState = gatewayDebugCaptureStateComplete
		default:
			a.meta.CaptureState = gatewayDebugCaptureStatePartial
		}
		if a.captureErr != nil {
			a.meta.Error = strings.TrimSpace(a.captureErr.Error())
		}
		if a.requestFile != nil {
			if closeErr := a.requestFile.Close(); closeErr != nil {
				a.setCaptureErrorLocked(closeErr)
			}
			a.requestFile = nil
		}
		if a.responseFile != nil {
			if closeErr := a.responseFile.Close(); closeErr != nil {
				a.setCaptureErrorLocked(closeErr)
			}
			a.responseFile = nil
		}
		if writeErr := a.writeMetaLocked(); writeErr != nil {
			slog.Warn("gateway debug capture final metadata write failed", "id", a.meta.ID, "error", writeErr)
		}
		a.mu.Unlock()
		if a.service != nil {
			a.service.activeDirs.Delete(a.dir)
		}
	})
}

func (a *GatewayDebugCaptureAttempt) writeRequest(data []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.meta.RequestBytes += int64(len(data))
	a.writeCappedLocked(a.requestFile, data, &a.meta.RequestCapturedBytes, &a.meta.RequestTruncated)
}

func (a *GatewayDebugCaptureAttempt) writeResponse(data []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.meta.ResponseBytes += int64(len(data))
	a.writeCappedLocked(a.responseFile, data, &a.meta.ResponseCapturedBytes, &a.meta.ResponseTruncated)
}

func (a *GatewayDebugCaptureAttempt) writeCappedLocked(file *os.File, data []byte, captured *int64, truncated *bool) {
	if len(data) == 0 || file == nil || a.captureErr != nil {
		return
	}
	remaining := a.maxBodyBytes - *captured
	if remaining <= 0 {
		*truncated = true
		return
	}
	toWrite := data
	if int64(len(toWrite)) > remaining {
		toWrite = toWrite[:remaining]
		*truncated = true
	}
	n, err := file.Write(toWrite)
	*captured += int64(n)
	if err != nil {
		a.setCaptureErrorLocked(err)
	}
	if n < len(toWrite) {
		a.setCaptureErrorLocked(io.ErrShortWrite)
	}
}

func (a *GatewayDebugCaptureAttempt) finishRequest(sawEOF bool, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.finishRequestLocked(sawEOF, err)
}

func (a *GatewayDebugCaptureAttempt) finishRequestLocked(sawEOF bool, err error) {
	if a.requestClosed {
		return
	}
	a.requestClosed = true
	if err != nil {
		a.setCaptureErrorLocked(err)
	}
	a.meta.RequestComplete = sawEOF || (a.requestExpected >= 0 && a.meta.RequestBytes >= a.requestExpected)
	if a.requestFile != nil {
		if closeErr := a.requestFile.Close(); closeErr != nil {
			a.setCaptureErrorLocked(closeErr)
		}
		a.requestFile = nil
	}
}

func (a *GatewayDebugCaptureAttempt) finishResponse(sawEOF bool, err error) {
	a.mu.Lock()
	if a.responseClosed {
		a.mu.Unlock()
		return
	}
	a.responseClosed = true
	if err != nil {
		a.setCaptureErrorLocked(err)
	}
	a.meta.ResponseComplete = sawEOF || (a.responseExpected >= 0 && a.meta.ResponseBytes >= a.responseExpected)
	a.mu.Unlock()
	a.Finish(err)
}

func (a *GatewayDebugCaptureAttempt) setCaptureErrorLocked(err error) {
	if err == nil || a.captureErr != nil {
		return
	}
	a.captureErr = err
	a.meta.Error = strings.TrimSpace(err.Error())
}

func (a *GatewayDebugCaptureAttempt) writeMetaLocked() error {
	blob, err := json.MarshalIndent(a.meta, "", "  ")
	if err != nil {
		return err
	}
	tmp := a.metaPath + ".tmp-" + uuid.NewString()
	if err := os.WriteFile(tmp, blob, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, a.metaPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

type gatewayDebugRequestBody struct {
	io.ReadCloser
	attempt *GatewayDebugCaptureAttempt
	once    sync.Once
}

func (b *gatewayDebugRequestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.attempt.writeRequest(p[:n])
	}
	if err != nil {
		b.once.Do(func() { b.attempt.finishRequest(errors.Is(err, io.EOF), nonEOFError(err)) })
	}
	return n, err
}

func (b *gatewayDebugRequestBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { b.attempt.finishRequest(false, err) })
	return err
}

type gatewayDebugResponseBody struct {
	io.ReadCloser
	attempt *GatewayDebugCaptureAttempt
	once    sync.Once
}

func (b *gatewayDebugResponseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.attempt.writeResponse(p[:n])
	}
	if err != nil {
		b.once.Do(func() { b.attempt.finishResponse(errors.Is(err, io.EOF), nonEOFError(err)) })
	}
	return n, err
}

func (b *gatewayDebugResponseBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { b.attempt.finishResponse(false, err) })
	return err
}

func nonEOFError(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func sanitizeDebugURL(value *url.URL) string {
	if value == nil {
		return ""
	}
	clone := *value
	if clone.RawQuery != "" {
		query := clone.Query()
		for key, values := range query {
			redacted := make([]string, len(values))
			for i := range redacted {
				redacted[i] = "[redacted]"
			}
			query[key] = redacted
		}
		clone.RawQuery = query.Encode()
	}
	clone.User = nil
	return clone.String()
}

func sanitizeDebugHeaders(headers http.Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		name := strings.TrimSpace(key)
		if name == "" {
			continue
		}
		value := strings.Join(headers[key], ", ")
		if isSensitiveDebugHeader(name) {
			sum := sha256.Sum256([]byte(value))
			out[name] = fmt.Sprintf("[redacted; len=%d; sha256=%s]", len(value), hex.EncodeToString(sum[:8]))
			continue
		}
		out[name] = value
	}
	return out
}

func isSensitiveDebugHeader(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, token := range []string{"authorization", "cookie", "api-key", "apikey", "token", "secret", "signature"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func (s *GatewayDebugCaptureService) List(limit int, accountIDs ...int64) ([]GatewayDebugCaptureSummary, error) {
	if s == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	accountID := int64(0)
	if len(accountIDs) > 0 {
		accountID = accountIDs[0]
	}
	entries, err := os.ReadDir(s.baseDir)
	if errors.Is(err, os.ErrNotExist) {
		return []GatewayDebugCaptureSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	// IDs begin with a fixed-width UTC timestamp, so reverse lexical order is
	// newest-first and lets the common unfiltered list stop at limit.
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	summaries := make([]GatewayDebugCaptureSummary, 0, min(limit, len(entries)))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		blob, readErr := os.ReadFile(filepath.Join(s.baseDir, entry.Name(), gatewayDebugMetaFile))
		if readErr != nil {
			continue
		}
		var meta GatewayDebugCaptureMeta
		if json.Unmarshal(blob, &meta) != nil {
			continue
		}
		if accountID > 0 && meta.AccountID != accountID {
			continue
		}
		summaries = append(summaries, summaryFromGatewayDebugMeta(meta))
		if len(summaries) >= limit {
			break
		}
	}
	return summaries, nil
}

func summaryFromGatewayDebugMeta(meta GatewayDebugCaptureMeta) GatewayDebugCaptureSummary {
	return GatewayDebugCaptureSummary{
		ID: meta.ID, StartedAt: meta.StartedAt, FinishedAt: meta.FinishedAt, DurationMs: meta.DurationMs,
		Attempt: meta.Attempt, Method: meta.Method, UpstreamURL: meta.UpstreamURL, Path: meta.Path,
		Endpoint: meta.Endpoint, Model: meta.Model, Stream: meta.Stream, Platform: meta.Platform,
		AccountType: meta.AccountType, AccountID: meta.AccountID, AccountName: meta.AccountName,
		APIKeyID: meta.APIKeyID, APIKeyName: meta.APIKeyName, UserID: meta.UserID, GroupID: meta.GroupID,
		Status: meta.Status, CaptureState: meta.CaptureState, RequestBytes: meta.RequestBytes,
		RequestCapturedBytes: meta.RequestCapturedBytes, ResponseBytes: meta.ResponseBytes,
		ResponseCapturedBytes: meta.ResponseCapturedBytes, RequestTruncated: meta.RequestTruncated,
		ResponseTruncated: meta.ResponseTruncated, RequestID: meta.RequestID,
		ClientRequestID: meta.ClientRequestID, Error: meta.Error,
	}
}

func (s *GatewayDebugCaptureService) GetMeta(id string) (*GatewayDebugCaptureMeta, error) {
	dir, err := s.captureDir(id)
	if err != nil {
		return nil, err
	}
	blob, err := os.ReadFile(filepath.Join(dir, gatewayDebugMetaFile))
	if err != nil {
		return nil, err
	}
	var meta GatewayDebugCaptureMeta
	if err := json.Unmarshal(blob, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func (s *GatewayDebugCaptureService) BodyPath(id, kind string) (string, string, error) {
	dir, err := s.captureDir(id)
	if err != nil {
		return "", "", err
	}
	name := gatewayDebugRequestFile
	contentType := "application/octet-stream"
	if kind == "response" {
		name = gatewayDebugResponseFile
	}
	meta, metaErr := s.GetMeta(id)
	if metaErr == nil {
		if kind == "response" && meta.ResponseContentType != "" {
			contentType = meta.ResponseContentType
		} else if kind == "request" && meta.RequestContentType != "" {
			contentType = meta.RequestContentType
		}
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err != nil {
		return "", "", err
	}
	return path, contentType, nil
}

func (s *GatewayDebugCaptureService) Delete(id string) error {
	dir, err := s.captureDir(id)
	if err != nil {
		return err
	}
	if _, active := s.activeDirs.Load(dir); active {
		return fmt.Errorf("gateway debug capture is still active")
	}
	return os.RemoveAll(dir)
}

func (s *GatewayDebugCaptureService) captureDir(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, `/\\`) || id == "." || id == ".." {
		return "", fmt.Errorf("invalid gateway debug capture id")
	}
	dir := filepath.Join(s.baseDir, id)
	if info, err := os.Stat(dir); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", os.ErrNotExist
	}
	return dir, nil
}

func (s *GatewayDebugCaptureService) Cleanup() error {
	if s == nil {
		return nil
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	entries, err := os.ReadDir(s.baseDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type captureDirInfo struct {
		path    string
		started time.Time
		size    int64
	}
	now := time.Now().UTC()
	remaining := make([]captureDirInfo, 0, len(entries))
	var total int64
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(s.baseDir, entry.Name())
		if _, active := s.activeDirs.Load(path); active {
			size, _ := directorySize(path)
			total += size
			remaining = append(remaining, captureDirInfo{path: path, started: now, size: size})
			continue
		}
		started := entryStartTime(entry)
		if blob, readErr := os.ReadFile(filepath.Join(path, gatewayDebugMetaFile)); readErr == nil {
			var meta GatewayDebugCaptureMeta
			if json.Unmarshal(blob, &meta) == nil && !meta.StartedAt.IsZero() {
				started = meta.StartedAt
			}
		}
		if s.retention > 0 && now.Sub(started) > s.retention {
			_ = os.RemoveAll(path)
			continue
		}
		size, _ := directorySize(path)
		total += size
		remaining = append(remaining, captureDirInfo{path: path, started: started, size: size})
	}
	if s.maxTotalBytes <= 0 || total <= s.maxTotalBytes {
		return nil
	}
	sort.Slice(remaining, func(i, j int) bool { return remaining[i].started.Before(remaining[j].started) })
	for _, item := range remaining {
		if total <= s.maxTotalBytes {
			break
		}
		if _, active := s.activeDirs.Load(item.path); active {
			continue
		}
		if err := os.RemoveAll(item.path); err == nil {
			total -= item.size
		}
	}
	return nil
}

func entryStartTime(entry os.DirEntry) time.Time {
	if info, err := entry.Info(); err == nil {
		return info.ModTime().UTC()
	}
	return time.Now().UTC()
}

func directorySize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry == nil || entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}
