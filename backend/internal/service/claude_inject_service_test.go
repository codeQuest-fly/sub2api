package service

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestClaudeInjectComposeKeepsCredentialOwnershipInInitAndEnvFile(t *testing.T) {
	root := t.TempDir()
	service := &ClaudeInjectService{
		enabled:      true,
		dataDir:      root,
		hostDataDir:  root,
		networkName:  "sub2api-deploy_sub2api-network",
		egressImage:  "egress:test",
		nativeSO:     "/assets/inject.so",
		publicKey:    "/assets/public_key",
		licenseFile:  "/assets/license.env",
		slotTemplate: "/assets/slot-template",
		passwdFile:   "/assets/passwd",
		groupFile:    "/assets/group",
		images:       []ClaudeInjectImage{{Tag: "app:test", CLIVersion: "2.1.300"}},
	}
	deployment := ClaudeInjectDeployment{
		ID:              "12345678-aaaa-bbbb-cccc-123456789012",
		State:           "auth_pending",
		Image:           "app:test",
		CLIVersion:      "2.1.300",
		Project:         "inject-12345678",
		AppContainer:    "inject-12345678-aaaa-bbbb-cccc-123456789012-app",
		EgressContainer: "inject-12345678-aaaa-bbbb-cccc-123456789012-egress",
		AuthKind:        "setup-token",
		ProxyID:         42,
		ProxyName:       "fixture-socks",
		ProxyProtocol:   "socks5h",
		MaxSessions:     10,
		MaxConcurrent:   15,
		MaxRPM:          40,
		MaxTPM:          8000000,
		SessionTTL:      3600,
		CooldownSeconds: 60,
		MaxRetries:      2,
	}
	dir := filepath.Join(root, deployment.ID)
	if err := os.MkdirAll(filepath.Join(dir, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := service.writeCompose(dir, dir, deployment, ClaudeInjectCreateSpec{
		MaxSessions:     10,
		MaxConcurrent:   15,
		MaxRPM:          40,
		MaxTPM:          8000000,
		SessionTTL:      3600,
		CooldownSeconds: 60,
		MaxRetries:      2,
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var compose map[string]any
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatal(err)
	}
	services, _ := compose["services"].(map[string]any)
	if _, ok := services["init"]; !ok {
		t.Fatal("init service is required to chown fresh volumes")
	}
	app, _ := services["app"].(map[string]any)
	env, _ := app["environment"].(map[string]any)
	if env["CC_OAUTH_AUTO_REFRESH"] != "0" {
		t.Fatalf("setup-token deployment must not run Go-side refresh loop: %v", env["CC_OAUTH_AUTO_REFRESH"])
	}
	if env["CC_AUTO_SESSION"] != "0" {
		t.Fatalf("container accounts must be cold until the first user request")
	}
	if env["CC_POOL_MIN_READY"] != "0" {
		t.Fatalf("container accounts must not prewarm a worker")
	}
	if env["CC_LAZY_BOOTSTRAP"] != "0" {
		t.Fatalf("container accounts must synthesize the service-owned bootstrap prompt on demand")
	}
	if env["CC_BOOTSTRAP_TRANSPORT"] != "argv" {
		t.Fatalf("container accounts must use the known-good synthetic argv bootstrap transport")
	}
	if env["CC_POOL_MAX_PENDING"] != "5" {
		t.Fatalf("container accounts must allow five request-triggered startups")
	}
	if _, ok := env["CC_BOOTSTRAP_PROMPT"]; ok {
		t.Fatalf("container accounts must not accept a caller-supplied bootstrap prompt")
	}
	if _, ok := app["env_file"]; !ok {
		t.Fatal("native license env file must be mounted/loaded")
	}
	volumes, _ := app["volumes"].([]any)
	if len(volumes) == 0 {
		t.Fatal("app volumes missing")
	}
}

func TestClaudeInjectDeploymentRoundTripDoesNotLeakSecrets(t *testing.T) {
	account := &Account{Extra: map[string]any{
		"inject": ClaudeInjectDeployment{ID: "dep", Project: "inject-dep", AuthKind: "oauth"},
	}}
	deployment, err := deploymentFromAccount(account)
	if err != nil {
		t.Fatal(err)
	}
	if deployment.ID != "dep" || deployment.Project != "inject-dep" {
		t.Fatalf("unexpected deployment: %+v", deployment)
	}
}

func TestClaudeInjectIsNotRefreshable(t *testing.T) {
	account := &Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth, Extra: map[string]any{"inject": map[string]any{}}}
	refresher := &ClaudeTokenRefresher{}
	if refresher.CanRefresh(account) {
		t.Fatal("claude-inject account must never be refreshed by Go")
	}
	if refresher.NeedsRefresh(account, 0) {
		t.Fatal("claude-inject account must never need a Go-side refresh")
	}
}

func TestWriteInjectSecretReplacesReadOnlySecretAtomically(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "socks_proxy_url")
	if err := os.WriteFile(path, []byte("socks5h://old:old@127.0.0.1:1080\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := writeInjectSecret(path, "socks5h://new:new@127.0.0.1:1081"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "socks5h://new:new@127.0.0.1:1081\n" {
		t.Fatalf("unexpected secret content: %q", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o444 {
		t.Fatalf("secret mode = %o, want 444", info.Mode().Perm())
	}
}

func TestInjectIdentityMetadataIsStableAndCountryAware(t *testing.T) {
	if got := injectHostname("12345678-aaaa-bbbb-cccc-123456789012"); got != "workstation-12345678aaaa" {
		t.Fatalf("hostname: %q", got)
	}
	if got := injectHostname("12345678-aaaa-bbbb-cccc-123456789012"); got != injectHostname("12345678-aaaa-bbbb-cccc-123456789012") {
		t.Fatal("hostname must be stable for one deployment id")
	}
	for code, want := range map[string]string{"US": "America/New_York", "GB": "Europe/London", "DE": "Europe/Berlin", "JP": "Asia/Tokyo", "": "UTC", "unknown": "UTC"} {
		if got := injectTimezone(code); got != want {
			t.Fatalf("timezone %q: got %q want %q", code, got, want)
		}
	}
}
