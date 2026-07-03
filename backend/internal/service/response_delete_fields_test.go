package service

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestParseResponseDeleteFieldsConfigSupportsTextAndJSONArray(t *testing.T) {
	paths, err := ParseResponseDeleteFieldsConfig(" copilot_usage\nmessage.usage.inference_geo, copilot_usage ")
	if err != nil {
		t.Fatalf("ParseResponseDeleteFieldsConfig returned error: %v", err)
	}
	if got, want := strings.Join(paths, ","), "copilot_usage,message.usage.inference_geo"; got != want {
		t.Fatalf("paths = %q, want %q", got, want)
	}

	paths, err = ParseResponseDeleteFieldsConfig(`["usage.output_tokens_details.thinking_tokens","copilot_usage"]`)
	if err != nil {
		t.Fatalf("ParseResponseDeleteFieldsConfig JSON returned error: %v", err)
	}
	if got, want := strings.Join(paths, ","), "usage.output_tokens_details.thinking_tokens,copilot_usage"; got != want {
		t.Fatalf("json paths = %q, want %q", got, want)
	}
}

func TestDeleteJSONFieldsFromBytes(t *testing.T) {
	body := []byte(`{"id":"msg_1","copilot_usage":{"total":1},"usage":{"input_tokens":10,"output_tokens_details":{"thinking_tokens":2}}}`)
	cleaned, changed := deleteJSONFieldsFromBytes(body, []string{
		"copilot_usage",
		"usage.output_tokens_details.thinking_tokens",
	})
	if !changed {
		t.Fatal("expected body to be changed")
	}
	text := string(cleaned)
	if strings.Contains(text, "copilot_usage") || strings.Contains(text, "thinking_tokens") {
		t.Fatalf("cleaned body still contains deleted fields: %s", text)
	}
	if !strings.Contains(text, `"id":"msg_1"`) || !strings.Contains(text, `"input_tokens":10`) {
		t.Fatalf("cleaned body lost expected fields: %s", text)
	}
}

func TestDeleteJSONFieldsFromSSEBody(t *testing.T) {
	body := []byte(strings.Join([]string{
		"event: message_start",
		`data: {"message":{"usage":{"inference_geo":"global","input_tokens":10}},"type":"message_start"}`,
		"",
		"event: message_delta",
		`data: {"copilot_usage":{"total_nano_aiu":12500000},"usage":{"output_tokens":3},"type":"message_delta"}`,
		"",
		"data: [DONE]",
		"",
	}, "\n"))

	cleaned, changed := deleteJSONFieldsFromSSEBody(body, []string{
		"message.usage.inference_geo",
		"copilot_usage",
	})
	if !changed {
		t.Fatal("expected SSE body to be changed")
	}
	text := string(cleaned)
	if strings.Contains(text, "inference_geo") || strings.Contains(text, "copilot_usage") {
		t.Fatalf("cleaned SSE still contains deleted fields: %s", text)
	}
	if !strings.Contains(text, "event: message_start") || !strings.Contains(text, "data: [DONE]") || !strings.Contains(text, `"output_tokens":3`) {
		t.Fatalf("cleaned SSE lost expected content: %s", text)
	}
}

func TestDeleteJSONFieldsFromSSEDataLinePreservesNonJSON(t *testing.T) {
	line, changed := deleteJSONFieldsFromSSEDataLine("data: [DONE]", []string{"type"})
	if changed || line != "data: [DONE]" {
		t.Fatalf("[DONE] line changed: changed=%v line=%q", changed, line)
	}

	line, changed = deleteJSONFieldsFromSSEDataLine("data: hello", []string{"type"})
	if changed || line != "data: hello" {
		t.Fatalf("non-JSON line changed: changed=%v line=%q", changed, line)
	}
}

func TestParseResponseReplaceRulesConfigSupportsTextAndJSONArray(t *testing.T) {
	rules, err := ParseResponseReplaceRulesConfig("id msg_vrtx -> msg_")
	if err != nil {
		t.Fatalf("ParseResponseReplaceRulesConfig returned error: %v", err)
	}
	if len(rules) != 1 {
		t.Fatalf("rules len = %d, want 1", len(rules))
	}
	if got := rules[0]; got.Path != "id" || got.From != "msg_vrtx" || got.To != "msg_" || !got.Enabled {
		t.Fatalf("rule = %#v", got)
	}

	rules, err = ParseResponseReplaceRulesConfig(`[{"path":"message.id","from":"msg_vrtx","to":"msg_"},{"field":"id","search":"old","replace":"new","enabled":false}]`)
	if err != nil {
		t.Fatalf("ParseResponseReplaceRulesConfig JSON returned error: %v", err)
	}
	if len(rules) != 1 {
		t.Fatalf("json rules len = %d, want 1", len(rules))
	}
	if got := rules[0]; got.Path != "message.id" || got.From != "msg_vrtx" || got.To != "msg_" {
		t.Fatalf("json rule = %#v", got)
	}
}

func TestTransformJSONResponseFieldsReplacesRecursiveFieldName(t *testing.T) {
	body := []byte(`{"id":"msg_vrtxtop","message":{"id":"msg_vrtxinner","other":"msg_vrtxstays"},"items":[{"id":"msg_vrtxitem"}]}`)
	out, changed := transformJSONResponseFields(body, nil, []ResponseReplaceRule{
		{Path: "id", From: "msg_vrtx", To: "msg_", Enabled: true},
	})
	if !changed {
		t.Fatal("expected body to be changed")
	}
	text := string(out)
	if !strings.Contains(text, `"id":"msg_top"`) || !strings.Contains(text, `"id":"msg_inner"`) || !strings.Contains(text, `"id":"msg_item"`) {
		t.Fatalf("id fields were not replaced recursively: %s", text)
	}
	if !strings.Contains(text, `"other":"msg_vrtxstays"`) {
		t.Fatalf("non-matching field was unexpectedly changed: %s", text)
	}
}

func TestTransformJSONResponseFieldsReplacesExactPath(t *testing.T) {
	body := []byte(`{"id":"msg_vrtxtop","message":{"id":"msg_vrtxinner"}}`)
	out, changed := transformJSONResponseFields(body, nil, []ResponseReplaceRule{
		{Path: "message.id", From: "msg_vrtx", To: "msg_", Enabled: true},
	})
	if !changed {
		t.Fatal("expected body to be changed")
	}
	if got := gjson.GetBytes(out, "id").String(); got != "msg_vrtxtop" {
		t.Fatalf("top-level id = %q, want unchanged", got)
	}
	if got := gjson.GetBytes(out, "message.id").String(); got != "msg_inner" {
		t.Fatalf("message.id = %q, want replaced", got)
	}
}

func TestTransformJSONFieldsInSSEDataLineReplacesJSONAndPreservesDone(t *testing.T) {
	line, changed := transformJSONFieldsInSSEDataLine(
		`data: {"message":{"id":"msg_vrtxinner"},"id":"msg_vrtxtop"}`,
		nil,
		[]ResponseReplaceRule{{Path: "id", From: "msg_vrtx", To: "msg_", Enabled: true}},
	)
	if !changed {
		t.Fatal("expected SSE data line to be changed")
	}
	if !strings.Contains(line, `"id":"msg_inner"`) || !strings.Contains(line, `"id":"msg_top"`) {
		t.Fatalf("SSE data line was not replaced recursively: %s", line)
	}

	done, changed := transformJSONFieldsInSSEDataLine(
		"data: [DONE]",
		nil,
		[]ResponseReplaceRule{{Path: "id", From: "msg_vrtx", To: "msg_", Enabled: true}},
	)
	if changed || done != "data: [DONE]" {
		t.Fatalf("[DONE] line changed: changed=%v line=%q", changed, done)
	}
}
