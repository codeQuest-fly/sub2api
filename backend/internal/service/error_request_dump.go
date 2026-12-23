package service

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
)

const (
	errorRequestDumpDirEnv     = "SUB2API_ERROR_REQUEST_DUMP_DIR"
	errorRequestDumpRetention  = 7 * 24 * time.Hour
	errorRequestDumpDefaultDir = "/app/data/error-requests"
)

var safeErrorRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

type failedRequestDumpMeta struct {
	RequestID             string    `json:"request_id"`
	ClientRequestID       string    `json:"client_request_id,omitempty"`
	CreatedAt             time.Time `json:"created_at"`
	AccountID             int64     `json:"account_id,omitempty"`
	AccountName           string    `json:"account_name,omitempty"`
	Platform              string    `json:"platform,omitempty"`
	Model                 string    `json:"model,omitempty"`
	RequestPath           string    `json:"request_path,omitempty"`
	Stream                bool      `json:"stream"`
	ClientAnthropicBeta   string    `json:"client_anthropic_beta,omitempty"`
	UpstreamAnthropicBeta string    `json:"upstream_anthropic_beta,omitempty"`
	UpstreamURL           string    `json:"upstream_url,omitempty"`
	UpstreamStatus        int       `json:"upstream_status,omitempty"`
	Error                 string    `json:"error,omitempty"`
	ClientBodyBytes       int       `json:"client_body_bytes"`
	UpstreamBodyBytes     int       `json:"upstream_body_bytes"`
	ClientBodyFile        string    `json:"client_body_file"`
	UpstreamBodyFile      string    `json:"upstream_body_file"`
}

func errorRequestDumpDir() string {
	if dir := strings.TrimSpace(os.Getenv(errorRequestDumpDirEnv)); dir != "" {
		return dir
	}
	if info, err := os.Stat("/app/data"); err == nil && info.IsDir() {
		return errorRequestDumpDefaultDir
	}
	return ""
}

func safeErrorRequestDumpID(c *gin.Context) string {
	if c != nil && c.Request != nil {
		if value, ok := c.Request.Context().Value(ctxkey.RequestID).(string); ok {
			value = strings.TrimSpace(value)
			if safeErrorRequestID.MatchString(value) {
				return value
			}
		}
	}
	if c != nil {
		if value := strings.TrimSpace(c.GetHeader("X-Request-ID")); safeErrorRequestID.MatchString(value) {
			return value
		}
	}
	return "unknown-" + time.Now().UTC().Format("20060102T150405.000000000Z")
}

func cleanupErrorRequestDumps(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) < errorRequestDumpRetention {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}

func writePrivateFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// dumpFailedGatewayRequest persists the complete client body and the final
// upstream wire body for a failed request so operators can inspect message
// ordering/fields after an upstream 4xx/5xx. Files are private and stored
// under the dedicated data directory (or SUB2API_ERROR_REQUEST_DUMP_DIR).
func dumpFailedGatewayRequest(
	c *gin.Context,
	account *Account,
	parsed *ParsedRequest,
	originalBody, upstreamBody []byte,
	upstreamURL, upstreamBeta string,
	err error,
) {
	if err == nil {
		return
	}
	dir := errorRequestDumpDir()
	if dir == "" {
		return
	}
	requestID := safeErrorRequestDumpID(c)
	requestDir := filepath.Join(dir, requestID)
	if err := os.MkdirAll(requestDir, 0o700); err != nil {
		slog.Warn("failed to create error request dump directory", "error", err)
		return
	}
	now := time.Now().UTC()
	cleanupErrorRequestDumps(dir, now)

	clientPath := filepath.Join(requestDir, "client.body")
	upstreamPath := filepath.Join(requestDir, "upstream.body")
	metaPath := filepath.Join(requestDir, "meta.json")
	if err := writePrivateFile(clientPath, originalBody); err != nil {
		slog.Warn("failed to write client request dump", "error", err)
		return
	}
	if err := writePrivateFile(upstreamPath, upstreamBody); err != nil {
		slog.Warn("failed to write upstream request dump", "error", err)
		return
	}

	meta := failedRequestDumpMeta{
		RequestID:             requestID,
		CreatedAt:             now,
		ClientBodyBytes:       len(originalBody),
		UpstreamBodyBytes:     len(upstreamBody),
		ClientBodyFile:        "client.body",
		UpstreamBodyFile:      "upstream.body",
		UpstreamURL:           upstreamURL,
		UpstreamAnthropicBeta: upstreamBeta,
		Error:                 err.Error(),
	}
	var fail *UpstreamFailoverError
	if errors.As(err, &fail) && fail != nil {
		meta.UpstreamStatus = fail.StatusCode
	}
	if c != nil && c.Request != nil {
		meta.ClientRequestID, _ = c.Request.Context().Value(ctxkey.ClientRequestID).(string)
		meta.RequestPath = c.Request.URL.Path
		meta.ClientAnthropicBeta = getHeaderRaw(c.Request.Header, "anthropic-beta")
	}
	if parsed != nil {
		meta.Model = parsed.Model
		meta.Stream = parsed.Stream
	}
	if account != nil {
		meta.AccountID = account.ID
		meta.AccountName = account.Name
		meta.Platform = account.Platform
	}
	data, marshalErr := json.MarshalIndent(meta, "", "  ")
	if marshalErr != nil {
		slog.Warn("failed to marshal error request dump metadata", "error", marshalErr)
		return
	}
	data = append(data, '\n')
	if err := writePrivateFile(metaPath, data); err != nil {
		slog.Warn("failed to write error request dump metadata", "error", err)
		return
	}
	slog.Info("failed gateway request body saved", "request_id", requestID, "dir", requestDir)
}
