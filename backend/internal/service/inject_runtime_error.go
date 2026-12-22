package service

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func injectRuntimeStatus(reason GatewayFailureReason) int {
	switch reason {
	case "runtime_restart_required":
		return http.StatusServiceUnavailable
	case "native_tail_timeout", "runtime_abort_stalled":
		return http.StatusGatewayTimeout
	default:
		return 0
	}
}

func (e *UpstreamFailoverError) IsInjectRuntimeFailure() bool {
	return e != nil && e.NextAccountAction == NextAccountStop && e.RequestScopedTransient &&
		e.StatusCode != 0 && e.StatusCode == injectRuntimeStatus(e.Reason) && e.ClientStatusCode == e.StatusCode
}

// HTTP failures require the matching status. For a 200 SSE stream the error
// envelope carries the semantic status; never infer it from message text.
func classifyInjectRuntimeError(account *Account, status int, body []byte) *UpstreamFailoverError {
	if !account.IsClaudeInject() || !json.Valid(body) {
		return nil
	}
	kind := gjson.GetBytes(body, "type")
	if (status == http.StatusOK || kind.Exists()) && kind.String() != "error" {
		return nil
	}
	code := gjson.GetBytes(body, "error.code")
	typ := gjson.GetBytes(body, "error.type")
	if !code.Exists() {
		code = typ
	} else if typ.Exists() && typ.String() != code.String() {
		return nil
	}
	reason := GatewayFailureReason(code.String())
	semantic := injectRuntimeStatus(reason)
	if semantic == 0 || (status != http.StatusOK && status != semantic) {
		return nil
	}
	message := "Upstream worker unavailable"
	if semantic == http.StatusGatewayTimeout {
		message = "Upstream worker timed out"
	}
	return &UpstreamFailoverError{
		StatusCode: semantic, ClientStatusCode: semantic, ClientMessage: message,
		Stage: GatewayFailureStageInference, Scope: GatewayFailureScopeRequest, Reason: reason,
		NextAccountAction: NextAccountStop, RequestScopedTransient: true,
	}
}

func recordInjectRuntimeFailure(c *gin.Context, account *Account, fail *UpstreamFailoverError) {
	if c != nil {
		c.Set(OpsUpstreamErrorDetailKey, "")
	}
	setOpsUpstreamError(c, fail.StatusCode, fail.ClientMessage, "")
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		Platform: account.Platform, AccountID: account.ID, Passthrough: account.IsAnthropicAPIKeyPassthroughEnabled(),
		UpstreamStatusCode: fail.StatusCode, Kind: "inject_runtime_error", Message: fail.ClientMessage,
		Stage: string(fail.Stage), Scope: string(fail.Scope), Reason: string(fail.Reason),
	})
}

// Inspect a complete Inject event before either relay writes its event: line.
// All other accounts retain line-at-a-time delivery. Only the reader goroutine
// touches the scanner; response writes and Ops state stay on the caller.
func scanAnthropicLines(scanner *bufio.Scanner, account *Account, limit int, lastReadAt *int64, send func(string) bool) error {
	inject := account.IsClaudeInject()
	var lines []string
	size := 0
	flush := func() (bool, error) {
		var data []string
		for _, line := range lines {
			if value, ok := extractAnthropicSSEDataLine(line); ok {
				data = append(data, value)
			}
		}
		payload := strings.Join(data, "\n")
		if gjson.Get(payload, "type").String() == "error" {
			if fail := classifyInjectRuntimeError(account, http.StatusOK, []byte(payload)); fail != nil {
				return false, fail
			}
		}
		for _, line := range lines {
			if !send(line) {
				return false, nil
			}
		}
		clear(lines)
		lines, size = lines[:0], 0
		return true, nil
	}
	for scanner.Scan() {
		atomic.StoreInt64(lastReadAt, time.Now().UnixNano())
		line := scanner.Text()
		if inject {
			if line != "" {
				size += len(line) + 1
				if size > limit {
					return bufio.ErrTooLong
				}
				lines = append(lines, line)
				continue
			}
			if ok, err := flush(); !ok {
				return err
			}
		}
		if !send(line) {
			return nil
		}
	}
	if len(lines) > 0 {
		if ok, err := flush(); !ok {
			return err
		}
	}
	return scanner.Err()
}

func finishInjectStreamFailure(c *gin.Context, account *Account, fail *UpstreamFailoverError, result *streamingResult) (*streamingResult, error) {
	recordInjectRuntimeFailure(c, account, fail)
	if !c.Writer.Written() && !result.clientDisconnect && !result.usage.hasObservedTokens() {
		// No client bytes yet: let the handler write the actual HTTP status.
		return nil, fail
	}
	MarkOpsStreamFailure(c, "upstream_error", string(fail.Reason), fail.ClientMessage, fail.StatusCode)
	if !IsResponseCommitted(c) {
		MarkResponseCommitted(c)
		if !result.clientDisconnect {
			_, err := fmt.Fprintf(c.Writer, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"upstream_error\",\"message\":%q}}\n\n", fail.ClientMessage)
			if err != nil {
				result.clientDisconnect = true
			} else {
				c.Writer.Flush()
			}
		}
	}
	// An UpstreamFailoverError would discard partial usage in both callers.
	return result, errors.New(string(fail.Reason))
}

// Preserve the complete body and its original Close for the existing warmup,
// rate-limit and failover paths, including when the inspection bound is hit.
func checkInjectRuntimeResponse(c *gin.Context, account *Account, resp *http.Response) *UpstreamFailoverError {
	if !account.IsClaudeInject() || resp == nil || resp.Body == nil ||
		(resp.StatusCode != http.StatusServiceUnavailable && resp.StatusCode != http.StatusGatewayTimeout) {
		return nil
	}
	original := resp.Body
	body, err := io.ReadAll(io.LimitReader(original, gatewayUpstreamErrorBodyReadLimit+1))
	if err == nil && int64(len(body)) <= gatewayUpstreamErrorBodyReadLimit {
		if fail := classifyInjectRuntimeError(account, resp.StatusCode, body); fail != nil {
			_ = original.Close()
			recordInjectRuntimeFailure(c, account, fail)
			return fail
		}
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), original), original}
	return nil
}
