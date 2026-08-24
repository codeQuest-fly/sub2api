package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetAnthropicAPIKeyAuthHeaderSupportsHeaderLine(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer inbound")
	headers.Set("X-Api-Key", "default-key")
	headers.Set("X-Goog-Api-Key", "goog-key")

	setAnthropicAPIKeyAuthHeader(headers, nil, "authorization:Bearer copilot-token")

	require.Equal(t, "Bearer copilot-token", getHeaderRaw(headers, "authorization"))
	require.Empty(t, getHeaderRaw(headers, "x-api-key"))
	require.Empty(t, getHeaderRaw(headers, "x-goog-api-key"))
}

func TestSetAnthropicAPIKeyAuthHeaderFallsBackToXAPIKey(t *testing.T) {
	headers := http.Header{}

	setAnthropicAPIKeyAuthHeader(headers, nil, "sk-ant-test")

	require.Equal(t, "sk-ant-test", getHeaderRaw(headers, "x-api-key"))
	require.Empty(t, getHeaderRaw(headers, "authorization"))
}

func TestSetAnthropicAPIKeyAuthHeaderIgnoresNonAuthHeaderLine(t *testing.T) {
	headers := http.Header{}

	setAnthropicAPIKeyAuthHeader(headers, nil, "User-Agent: copilot/1.0")

	require.Equal(t, "User-Agent: copilot/1.0", getHeaderRaw(headers, "x-api-key"))
	require.Empty(t, getHeaderRaw(headers, "user-agent"))
}

func TestSetAnthropicAPIKeyAuthHeaderUsesBearerForGitHubCopilot(t *testing.T) {
	headers := http.Header{}

	setAnthropicAPIKeyAuthHeaderForBaseURL(headers, "gho_test-token", "https://api.individual.githubcopilot.com")

	require.Equal(t, "Bearer gho_test-token", getHeaderRaw(headers, "authorization"))
	require.Empty(t, getHeaderRaw(headers, "x-api-key"))
}
