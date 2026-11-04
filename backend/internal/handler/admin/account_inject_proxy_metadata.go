package admin

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// applyInjectProxyProbeMetadata copies the freshly probed proxy endpoint
// metadata onto a rebinding deployment. RebindProxy deliberately owns the
// routing/secret lifecycle; the handler owns the probe result, so it must
// overwrite stale cached metadata (not only fill empty fields).
func applyInjectProxyProbeMetadata(deployment *service.ClaudeInjectDeployment, probe *service.ProxyTestResult) {
	if deployment == nil || probe == nil {
		return
	}
	if ip := strings.TrimSpace(probe.IPAddress); ip != "" {
		deployment.ProxyExitIP = ip
	}
	if country := strings.TrimSpace(probe.Country); country != "" {
		deployment.ProxyCountry = country
	}
	if code := strings.TrimSpace(probe.CountryCode); code != "" {
		deployment.ProxyCountryCode = code
	}
}
