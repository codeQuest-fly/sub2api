package admin

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestApplyInjectProxyProbeMetadataOverwritesStaleExitIP(t *testing.T) {
	deployment := service.ClaudeInjectDeployment{
		ProxyExitIP:      "50.3.54.125",
		ProxyCountry:     "美国",
		ProxyCountryCode: "US",
	}
	probe := &service.ProxyTestResult{
		IPAddress:   " 206.135.155.4 ",
		Country:     "美国",
		CountryCode: "US",
	}

	applyInjectProxyProbeMetadata(&deployment, probe)

	require.Equal(t, "206.135.155.4", deployment.ProxyExitIP)
	require.Equal(t, "美国", deployment.ProxyCountry)
	require.Equal(t, "US", deployment.ProxyCountryCode)
}

func TestApplyInjectProxyProbeMetadataKeepsCachedValuesWhenProbeIsEmpty(t *testing.T) {
	deployment := service.ClaudeInjectDeployment{
		ProxyExitIP:      "50.3.54.125",
		ProxyCountry:     "美国",
		ProxyCountryCode: "US",
	}

	applyInjectProxyProbeMetadata(&deployment, &service.ProxyTestResult{})

	require.Equal(t, "50.3.54.125", deployment.ProxyExitIP)
	require.Equal(t, "美国", deployment.ProxyCountry)
	require.Equal(t, "US", deployment.ProxyCountryCode)
}

func TestApplyInjectProxyProbeMetadataIgnoresMissingInputs(t *testing.T) {
	deployment := service.ClaudeInjectDeployment{ProxyExitIP: "50.3.54.125"}
	applyInjectProxyProbeMetadata(&deployment, nil)
	applyInjectProxyProbeMetadata(nil, &service.ProxyTestResult{IPAddress: "206.135.155.4"})

	require.Equal(t, "50.3.54.125", deployment.ProxyExitIP)
}
