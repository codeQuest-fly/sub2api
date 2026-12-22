package handler

import (
	"encoding/json"
	"errors"

	"go.uber.org/zap"
)

// Parsing happens before account selection. Both payload snippets and parser
// messages may contain client data, so record only lengths and offsets.
func logRequestBodyParseFailure(reqLog *zap.Logger, body []byte, err error) {
	if reqLog == nil {
		return
	}
	if err == nil {
		var raw json.RawMessage
		err = json.Unmarshal(body, &raw)
	}
	fields := []zap.Field{zap.Int("body_len", len(body))}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		fields = append(fields, zap.Int64("syntax_offset", syntax.Offset))
	}
	reqLog.Warn("parse request body failed", fields...)
}
