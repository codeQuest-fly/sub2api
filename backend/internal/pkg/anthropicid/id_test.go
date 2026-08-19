package anthropicid

import (
	"regexp"
	"testing"
)

func TestGenerateMessageIDFormat(t *testing.T) {
	id := GenerateMessageID()
	if !regexp.MustCompile(`^msg_[0-9A-Za-z]{24}$`).MatchString(id) {
		t.Fatalf("GenerateMessageID() = %q, want Anthropic-style msg_ plus 24 base62 chars", id)
	}
}

func TestGenerateRequestIDFormat(t *testing.T) {
	id := GenerateRequestID()
	if !regexp.MustCompile(`^req_[0-9A-Za-z]{24}$`).MatchString(id) {
		t.Fatalf("GenerateRequestID() = %q, want Anthropic-style req_ plus 24 base62 chars", id)
	}
}

func TestGenerateIDsAreUnique(t *testing.T) {
	seen := make(map[string]struct{}, 1024)
	for i := 0; i < 1024; i++ {
		id := GenerateMessageID()
		if _, ok := seen[id]; ok {
			t.Fatalf("duplicate id generated: %s", id)
		}
		seen[id] = struct{}{}
	}
}

func TestGenerateTrimsPrefixUnderscore(t *testing.T) {
	id := Generate("msg_")
	if !regexp.MustCompile(`^msg_[0-9A-Za-z]{24}$`).MatchString(id) {
		t.Fatalf("Generate(%q) = %q", "msg_", id)
	}
}
