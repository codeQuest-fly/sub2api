package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

// ClaudeInjectDeployment is the non-secret metadata stored in Account.Extra.
// OAuth access/refresh tokens never enter this structure; they live only in the
// deployment's state volume and are refreshed inside the claude-inject app.
type ClaudeInjectDeployment struct {
	ID               string `json:"id" yaml:"id"`
	State            string `json:"state" yaml:"state"`
	Image            string `json:"image" yaml:"image"`
	ImageRef         string `json:"image_ref,omitempty" yaml:"image_ref,omitempty"`
	ImageDigest      string `json:"image_digest,omitempty" yaml:"image_digest,omitempty"`
	CLIVersion       string `json:"cli_version" yaml:"cli_version"`
	Project          string `json:"project" yaml:"project"`
	BaseURL          string `json:"base_url" yaml:"base_url"`
	ManagementURL    string `json:"management_url" yaml:"management_url"`
	NetworkSubnet    string `json:"network_subnet,omitempty" yaml:"network_subnet,omitempty"`
	AppContainer     string `json:"app_container" yaml:"app_container"`
	EgressContainer  string `json:"egress_container" yaml:"egress_container"`
	AuthKind         string `json:"auth_kind" yaml:"auth_kind"`
	AuthEmail        string `json:"auth_email,omitempty" yaml:"auth_email,omitempty"`
	ProxyID          int64  `json:"proxy_id,omitempty" yaml:"proxy_id,omitempty"`
	ProxyName        string `json:"proxy_name,omitempty" yaml:"proxy_name,omitempty"`
	ProxyProtocol    string `json:"proxy_protocol,omitempty" yaml:"proxy_protocol,omitempty"`
	ProxyHost        string `json:"proxy_host,omitempty" yaml:"proxy_host,omitempty"`
	ProxyPort        int    `json:"proxy_port,omitempty" yaml:"proxy_port,omitempty"`
	ProxyExitIP      string `json:"proxy_exit_ip,omitempty" yaml:"proxy_exit_ip,omitempty"`
	ProxyCountry     string `json:"proxy_country,omitempty" yaml:"proxy_country,omitempty"`
	ProxyCountryCode string `json:"proxy_country_code,omitempty" yaml:"proxy_country_code,omitempty"`
	Hostname         string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
	Timezone         string `json:"timezone,omitempty" yaml:"timezone,omitempty"`
	VersionID        string `json:"version_id,omitempty" yaml:"version_id,omitempty"`
	VersionLabel     string `json:"version_label,omitempty" yaml:"version_label,omitempty"`
	MaxSessions      int    `json:"max_sessions,omitempty" yaml:"max_sessions,omitempty"`
	MaxConcurrent    int    `json:"max_concurrent,omitempty" yaml:"max_concurrent,omitempty"`
	MaxRPM           int    `json:"max_rpm,omitempty" yaml:"max_rpm,omitempty"`
	MaxTPM           int    `json:"max_tpm,omitempty" yaml:"max_tpm,omitempty"`
	SessionTTL       int    `json:"session_ttl,omitempty" yaml:"session_ttl,omitempty"`
	CooldownSeconds  int    `json:"cooldown_seconds,omitempty" yaml:"cooldown_seconds,omitempty"`
	MaxRetries       int    `json:"max_retries,omitempty" yaml:"max_retries,omitempty"`
	LastError        string `json:"last_error,omitempty" yaml:"last_error,omitempty"`
	CreatedAt        int64  `json:"created_at" yaml:"created_at"`
	UpdatedAt        int64  `json:"updated_at" yaml:"updated_at"`
}

type ClaudeInjectImage struct {
	ID          string `json:"id,omitempty"`
	Label       string `json:"label,omitempty"`
	Tag         string `json:"tag"`
	CLIVersion  string `json:"cli_version"`
	ImageRef    string `json:"image_ref,omitempty"`
	ImageDigest string `json:"image_digest,omitempty"`
	Status      string `json:"status,omitempty"`
	IsDefault   bool   `json:"is_default,omitempty"`
	Notes       string `json:"notes,omitempty"`
	CreatedAt   int64  `json:"created_at,omitempty"`
	UpdatedAt   int64  `json:"updated_at,omitempty"`
	Image       string `json:"image,omitempty"`
}

type ClaudeInjectCreateSpec struct {
	Image            string
	CLIVersion       string
	SocksURL         string
	ProxyID          int64
	ProxyName        string
	ProxyProtocol    string
	ProxyHost        string
	ProxyPort        int
	ProxyExitIP      string
	ProxyCountry     string
	ProxyCountryCode string
	VersionID        string
	VersionLabel     string
	MaxSessions      int
	MaxConcurrent    int
	MaxRPM           int
	MaxTPM           int
	SessionTTL       int
	CooldownSeconds  int
	MaxRetries       int
	AuthKind         string
}

type ClaudeInjectStatus struct {
	Deployment     ClaudeInjectDeployment `json:"deployment"`
	App            string                 `json:"app"`
	Egress         string                 `json:"egress"`
	Ready          bool                   `json:"ready"`
	NativeReady    bool                   `json:"native_ready"`
	AuthConfigured bool                   `json:"auth_configured"`
	AuthEmail      string                 `json:"auth_email,omitempty"`
	AuthExpiresAt  int64                  `json:"auth_expires_at,omitempty"`
	AuthState      string                 `json:"auth_state,omitempty"`
	Email          string                 `json:"email,omitempty"`
	Error          string                 `json:"error,omitempty"`
}

// ClaudeInjectService provisions one isolated claude-inject app+egress stack
// per account. It deliberately uses Docker Compose as a narrow, auditable
// adapter and never performs Anthropic OAuth itself.
type ClaudeInjectService struct {
	enabled      bool
	dataDir      string
	hostDataDir  string
	networkName  string
	egressImage  string
	nativeSO     string
	publicKey    string
	licenseFile  string
	slotTemplate string
	passwdFile   string
	groupFile    string
	dockerHost   string
	composeBin   string
	subnets      *subnetAllocator
	images       []ClaudeInjectImage
	catalogMu    sync.Mutex
	proxyMu      sync.Mutex
	catalogPath  string
	httpClient   *http.Client
}

func NewClaudeInjectServiceFromEnv() *ClaudeInjectService {
	images := parseInjectImages(os.Getenv("INJECT_IMAGES"))
	if len(images) == 0 && os.Getenv("INJECT_IMAGE") != "" {
		images = []ClaudeInjectImage{{Tag: os.Getenv("INJECT_IMAGE"), CLIVersion: envOr("INJECT_CLI_VERSION", "2.1.300")}}
	}
	service := &ClaudeInjectService{
		enabled:      envBool("INJECT_ENABLED"),
		dataDir:      envOr("INJECT_DATA_DIR", "/app/data/inject"),
		hostDataDir:  envOr("INJECT_HOST_DATA_DIR", ""),
		networkName:  envOr("INJECT_SUB2API_NETWORK", "sub2api-deploy_sub2api-network"),
		egressImage:  envOr("INJECT_EGRESS_IMAGE", "claude-inject-reconstructed:20261015"),
		nativeSO:     os.Getenv("INJECT_NATIVE_SO"),
		publicKey:    os.Getenv("INJECT_NATIVE_PUBLIC_KEY"),
		licenseFile:  os.Getenv("INJECT_NATIVE_LICENSE"),
		slotTemplate: os.Getenv("INJECT_SLOT_TEMPLATE"),
		passwdFile:   envOr("INJECT_IDENTITY_PASSWD", ""),
		groupFile:    envOr("INJECT_IDENTITY_GROUP", ""),
		dockerHost:   os.Getenv("DOCKER_HOST"),
		composeBin:   envOr("INJECT_COMPOSE_BIN", "docker"),
		images:       images,
		catalogPath:  filepath.Join(envOr("INJECT_DATA_DIR", "/app/data/inject"), "versions.json"),
		httpClient:   &http.Client{Timeout: 20 * time.Second},
	}
	if allocator, err := newSubnetAllocator(service.dataDir); err != nil {
		log.Printf("claude-inject: subnet allocator disabled: %v", err)
	} else {
		service.subnets = allocator
	}
	return service
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseInjectImages(raw string) []ClaudeInjectImage {
	var images []ClaudeInjectImage
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		tag, version, ok := strings.Cut(entry, "=")
		if !ok {
			tag, version = entry, ""
		}
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		images = append(images, ClaudeInjectImage{Tag: tag, CLIVersion: strings.TrimSpace(version)})
	}
	return images
}

func (s *ClaudeInjectService) Enabled() bool { return s != nil && s.enabled }

func (s *ClaudeInjectService) Images() []ClaudeInjectImage {
	if s == nil {
		return nil
	}
	return append([]ClaudeInjectImage(nil), s.images...)
}

func (s *ClaudeInjectService) Versions() []ClaudeInjectImage {
	if s == nil {
		return nil
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	versions, err := s.loadVersionsLocked()
	if err != nil {
		return append([]ClaudeInjectImage(nil), s.images...)
	}
	return versions
}

func (s *ClaudeInjectService) AddVersion(tag, label, cliVersion, notes string) (ClaudeInjectImage, error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ClaudeInjectImage{}, errors.New("image tag is required")
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	versions, err := s.loadVersionsLocked()
	if err != nil {
		return ClaudeInjectImage{}, err
	}
	for _, version := range versions {
		if version.Tag == tag {
			return ClaudeInjectImage{}, errors.New("image version already exists")
		}
	}
	ref, digest, err := s.resolveImageRef(tag)
	if err != nil {
		return ClaudeInjectImage{}, err
	}
	now := time.Now().Unix()
	version := ClaudeInjectImage{
		ID: versionID(tag), Label: label, Tag: tag, CLIVersion: strings.TrimSpace(cliVersion),
		ImageRef: ref, ImageDigest: digest, Status: "active", Notes: notes,
		CreatedAt: now, UpdatedAt: now,
	}
	if version.CLIVersion == "" {
		version.CLIVersion = "unknown"
	}
	if len(versions) == 0 {
		version.IsDefault = true
	}
	versions = append(versions, version)
	if err := s.saveVersionsLocked(versions); err != nil {
		return ClaudeInjectImage{}, err
	}
	return version, nil
}

func (s *ClaudeInjectService) RefreshVersion(id string) (ClaudeInjectImage, error) {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	versions, err := s.loadVersionsLocked()
	if err != nil {
		return ClaudeInjectImage{}, err
	}
	for i := range versions {
		if versions[i].ID != id {
			continue
		}
		ref, digest, err := s.resolveImageRef(versions[i].Tag)
		if err != nil {
			return ClaudeInjectImage{}, err
		}
		versions[i].ImageRef = ref
		versions[i].ImageDigest = digest
		versions[i].UpdatedAt = time.Now().Unix()
		if err := s.saveVersionsLocked(versions); err != nil {
			return ClaudeInjectImage{}, err
		}
		return versions[i], nil
	}
	return ClaudeInjectImage{}, errors.New("image version not found")
}

func (s *ClaudeInjectService) UpdateVersion(id, status, label, notes string, isDefault *bool) (ClaudeInjectImage, error) {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	versions, err := s.loadVersionsLocked()
	if err != nil {
		return ClaudeInjectImage{}, err
	}
	for i := range versions {
		if versions[i].ID != id {
			continue
		}
		if status != "" {
			if status != "active" && status != "deprecated" && status != "banned" {
				return ClaudeInjectImage{}, errors.New("invalid version status")
			}
			versions[i].Status = status
		}
		if label != "" {
			versions[i].Label = label
		}
		if notes != "" {
			versions[i].Notes = notes
		}
		if isDefault != nil && *isDefault {
			for j := range versions {
				versions[j].IsDefault = false
			}
			versions[i].IsDefault = true
			if versions[i].Status == "" {
				versions[i].Status = "active"
			}
		}
		versions[i].UpdatedAt = time.Now().Unix()
		if err := s.saveVersionsLocked(versions); err != nil {
			return ClaudeInjectImage{}, err
		}
		return versions[i], nil
	}
	return ClaudeInjectImage{}, errors.New("image version not found")
}

func (s *ClaudeInjectService) loadVersionsLocked() ([]ClaudeInjectImage, error) {
	if s.catalogPath == "" {
		return append([]ClaudeInjectImage(nil), s.images...), nil
	}
	data, err := os.ReadFile(s.catalogPath)
	if err == nil {
		var versions []ClaudeInjectImage
		if err := json.Unmarshal(data, &versions); err != nil {
			return nil, err
		}
		changed := false
		known := make(map[string]struct{}, len(versions))
		for i := range versions {
			if versions[i].ID == "" {
				versions[i].ID = versionID(versions[i].Tag)
				changed = true
			}
			if versions[i].Status == "" {
				versions[i].Status = "active"
				changed = true
			}
			known[versions[i].Tag] = struct{}{}
		}
		// Keep the env catalog as a bootstrap seed, but allow the persisted
		// catalog to retain operator-added versions across restarts.
		for _, image := range s.images {
			if _, ok := known[image.Tag]; ok {
				continue
			}
			versions = append(versions, ClaudeInjectImage{
				ID: versionID(image.Tag), Label: image.CLIVersion, Tag: image.Tag,
				CLIVersion: image.CLIVersion, Status: "active",
				CreatedAt: time.Now().Unix(), UpdatedAt: time.Now().Unix(),
			})
			changed = true
		}
		if changed {
			if err := s.saveVersionsLocked(versions); err != nil {
				return nil, err
			}
		}
		return versions, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	versions := make([]ClaudeInjectImage, 0, len(s.images))
	for i, image := range s.images {
		versions = append(versions, ClaudeInjectImage{
			ID: versionID(image.Tag), Label: image.CLIVersion, Tag: image.Tag,
			CLIVersion: image.CLIVersion, Status: "active", IsDefault: i == 0,
			CreatedAt: time.Now().Unix(), UpdatedAt: time.Now().Unix(),
		})
	}
	if err := s.saveVersionsLocked(versions); err != nil {
		return nil, err
	}
	return versions, nil
}

func (s *ClaudeInjectService) saveVersionsLocked(versions []ClaudeInjectImage) error {
	if s.catalogPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.catalogPath), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(versions, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.catalogPath, data, 0o600)
}

func versionID(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return "v-" + hex.EncodeToString(sum[:8])
}

func (s *ClaudeInjectService) resolveImage(tag string) (ClaudeInjectImage, error) {
	for _, image := range s.images {
		if image.Tag == tag {
			if image.CLIVersion == "" {
				image.CLIVersion = "unknown"
			}
			return image, nil
		}
	}
	for _, image := range s.Versions() {
		if image.Tag == tag && image.Status == "active" {
			if image.CLIVersion == "" {
				image.CLIVersion = "unknown"
			}
			return image, nil
		}
	}
	return ClaudeInjectImage{}, fmt.Errorf("inject image is not in the configured catalog: %s", tag)
}

func (s *ClaudeInjectService) resolveImageRef(tag string) (string, string, error) {
	cmd := exec.Command(s.composeBin, "image", "inspect", tag, "--format", "{{json .RepoDigests}}")
	if s.dockerHost != "" {
		cmd.Env = append(os.Environ(), "DOCKER_HOST="+s.dockerHost)
	}
	output, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("resolve inject image digest: %w", err)
	}
	var digests []string
	if err := json.Unmarshal(output, &digests); err != nil {
		return "", "", fmt.Errorf("parse inject image digest: %w", err)
	}
	if len(digests) == 0 || !strings.Contains(digests[0], "@sha256:") {
		return "", "", errors.New("inject image has no immutable repo digest")
	}
	return digests[0], strings.SplitN(digests[0], "@", 2)[1], nil
}

// injectHostname is a stable, non-container-looking hostname for one account.
// It is persisted on the deployment so a compose rewrite does not rotate it.
func injectHostname(id string) string {
	short := strings.ReplaceAll(id, "-", "")
	if len(short) > 12 {
		short = short[:12]
	}
	return "workstation-" + short
}

// injectTimezone keeps the container's wall clock near the proxy's country.
// Unknown countries stay explicitly UTC rather than pretending Los Angeles.
func injectTimezone(countryCode string) string {
	switch strings.ToUpper(strings.TrimSpace(countryCode)) {
	case "US":
		return "America/New_York"
	case "CA":
		return "America/Toronto"
	case "GB", "UK":
		return "Europe/London"
	case "DE":
		return "Europe/Berlin"
	case "NL":
		return "Europe/Amsterdam"
	case "FR":
		return "Europe/Paris"
	case "JP":
		return "Asia/Tokyo"
	case "SG":
		return "Asia/Singapore"
	case "AU":
		return "Australia/Sydney"
	default:
		return "UTC"
	}
}

func deploymentHostname(deployment ClaudeInjectDeployment) string {
	if strings.TrimSpace(deployment.Hostname) != "" {
		return deployment.Hostname
	}
	return deployment.AppContainer
}

func deploymentTimezone(deployment ClaudeInjectDeployment) string {
	if strings.TrimSpace(deployment.Timezone) != "" {
		return deployment.Timezone
	}
	return "UTC"
}

func deploymentFromAccount(account *Account) (ClaudeInjectDeployment, error) {
	if account == nil || account.Extra == nil {
		return ClaudeInjectDeployment{}, errors.New("inject deployment metadata is missing")
	}
	raw, ok := account.Extra["inject"]
	if !ok {
		return ClaudeInjectDeployment{}, errors.New("account is not a claude-inject deployment")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return ClaudeInjectDeployment{}, err
	}
	var deployment ClaudeInjectDeployment
	if err := json.Unmarshal(data, &deployment); err != nil {
		return ClaudeInjectDeployment{}, err
	}
	if deployment.ID == "" || deployment.Project == "" {
		return ClaudeInjectDeployment{}, errors.New("inject deployment metadata is invalid")
	}
	return deployment, nil
}

func (s *ClaudeInjectService) hostDir(id string) string {
	if s.hostDataDir != "" {
		return filepath.Join(s.hostDataDir, id)
	}
	return filepath.Join(s.dataDir, id)
}

func (s *ClaudeInjectService) Create(ctx context.Context, spec ClaudeInjectCreateSpec) (ClaudeInjectDeployment, string, string, error) {
	if !s.Enabled() {
		return ClaudeInjectDeployment{}, "", "", errors.New("claude-inject deployment is disabled")
	}
	image, err := s.resolveImage(spec.Image)
	if err != nil {
		return ClaudeInjectDeployment{}, "", "", err
	}
	imageRef, imageDigest, err := s.resolveImageRef(image.Tag)
	if err != nil {
		return ClaudeInjectDeployment{}, "", "", err
	}
	if strings.TrimSpace(spec.SocksURL) == "" {
		return ClaudeInjectDeployment{}, "", "", errors.New("a SOCKS5 egress URL is required")
	}
	if spec.AuthKind == "" {
		spec.AuthKind = "oauth"
	}
	if spec.AuthKind != "oauth" && spec.AuthKind != "setup-token" {
		return ClaudeInjectDeployment{}, "", "", errors.New("container injection supports OAuth or Setup Token")
	}
	if spec.MaxSessions <= 0 {
		spec.MaxSessions = 10
	}
	if spec.MaxConcurrent <= 0 {
		spec.MaxConcurrent = 15
	}
	if spec.MaxRPM < 0 {
		spec.MaxRPM = 0
	}
	if spec.MaxTPM < 0 {
		spec.MaxTPM = 0
	}
	if spec.SessionTTL <= 0 {
		spec.SessionTTL = 3600
	}
	if spec.CooldownSeconds <= 0 {
		spec.CooldownSeconds = 60
	}
	if spec.MaxRetries < 0 {
		spec.MaxRetries = 0
	}
	if s.nativeSO == "" || s.publicKey == "" || s.licenseFile == "" || s.slotTemplate == "" {
		return ClaudeInjectDeployment{}, "", "", errors.New("inject native assets are not configured")
	}
	if s.hostDataDir != "" && filepath.Clean(s.hostDataDir) != filepath.Clean(s.dataDir) {
		return ClaudeInjectDeployment{}, "", "", errors.New("INJECT_HOST_DATA_DIR must be mounted at the same path as INJECT_DATA_DIR")
	}
	id := uuid.NewString()
	project := "inject-" + strings.ReplaceAll(id[:8], "-", "")
	hostDir := s.hostDir(id)
	dataDir := filepath.Join(s.dataDir, id)
	if err := os.MkdirAll(filepath.Join(dataDir, "secrets"), 0o700); err != nil {
		return ClaudeInjectDeployment{}, "", "", err
	}
	managementToken, err := randomToken()
	if err != nil {
		return ClaudeInjectDeployment{}, "", "", err
	}
	clientKey, err := randomToken()
	if err != nil {
		return ClaudeInjectDeployment{}, "", "", err
	}
	if err := s.writeSecretFiles(dataDir, managementToken, clientKey, spec.SocksURL); err != nil {
		return ClaudeInjectDeployment{}, "", "", err
	}
	deployment := ClaudeInjectDeployment{
		ID:               id,
		State:            "auth_pending",
		Image:            image.Tag,
		ImageRef:         imageRef,
		ImageDigest:      imageDigest,
		CLIVersion:       image.CLIVersion,
		Project:          project,
		BaseURL:          fmt.Sprintf("http://inject-%s-egress:8890", id),
		ManagementURL:    fmt.Sprintf("http://inject-%s-egress:8893", id),
		AppContainer:     "inject-" + id + "-app",
		EgressContainer:  "inject-" + id + "-egress",
		AuthKind:         spec.AuthKind,
		ProxyID:          spec.ProxyID,
		ProxyName:        spec.ProxyName,
		ProxyProtocol:    spec.ProxyProtocol,
		ProxyHost:        spec.ProxyHost,
		ProxyPort:        spec.ProxyPort,
		ProxyExitIP:      spec.ProxyExitIP,
		ProxyCountry:     spec.ProxyCountry,
		ProxyCountryCode: spec.ProxyCountryCode,
		Hostname:         injectHostname(id),
		Timezone:         injectTimezone(spec.ProxyCountryCode),
		VersionID:        spec.VersionID,
		VersionLabel:     spec.VersionLabel,
		MaxSessions:      spec.MaxSessions,
		MaxConcurrent:    spec.MaxConcurrent,
		MaxRPM:           spec.MaxRPM,
		MaxTPM:           spec.MaxTPM,
		SessionTTL:       spec.SessionTTL,
		CooldownSeconds:  spec.CooldownSeconds,
		MaxRetries:       spec.MaxRetries,
		CreatedAt:        time.Now().Unix(),
		UpdatedAt:        time.Now().Unix(),
	}
	if s.subnets != nil {
		subnet, err := s.subnets.Allocate(id)
		if err != nil {
			return ClaudeInjectDeployment{}, "", "", err
		}
		deployment.NetworkSubnet = subnet
	}
	if err := s.writeCompose(dataDir, hostDir, deployment, spec); err != nil {
		if s.subnets != nil {
			_ = s.subnets.Release(id)
		}
		return ClaudeInjectDeployment{}, "", "", err
	}
	if _, err := s.compose(ctx, dataDir, project, "up", "-d", "--remove-orphans"); err != nil {
		_ = s.Delete(ctx, deployment, false)
		return ClaudeInjectDeployment{}, "", "", err
	}
	if err := s.waitManagement(ctx, deployment.ManagementURL, managementToken, 90*time.Second); err != nil {
		_ = s.Delete(ctx, deployment, false)
		return ClaudeInjectDeployment{}, "", "", err
	}
	return deployment, clientKey, managementToken, nil
}

func randomToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *ClaudeInjectService) writeSecretFiles(dataDir, managementToken, clientKey, socksURL string) error {
	write := func(name, content string) error {
		path := filepath.Join(dataDir, "secrets", name)
		if err := os.WriteFile(path, []byte(content), 0o444); err != nil {
			return err
		}
		return nil
	}
	if err := write("management_token", managementToken+"\n"); err != nil {
		return err
	}
	if err := write("client_api_key", clientKey+"\n"); err != nil {
		return err
	}
	if err := write("socks_proxy_url", socksURL+"\n"); err != nil {
		return err
	}
	publicKey, err := os.ReadFile(s.publicKey)
	if err != nil {
		return fmt.Errorf("read native public key: %w", err)
	}
	if err := write("native_public_key", string(publicKey)); err != nil {
		return err
	}
	license, err := os.ReadFile(s.licenseFile)
	if err != nil {
		return fmt.Errorf("read native license: %w", err)
	}
	if err := write("native_license.env", string(license)); err != nil {
		return err
	}
	if s.passwdFile != "" {
		passwd, err := os.ReadFile(s.passwdFile)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dataDir, "secrets", "passwd"), passwd, 0o444); err != nil {
			return err
		}
	}
	if s.groupFile != "" {
		group, err := os.ReadFile(s.groupFile)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dataDir, "secrets", "group"), group, 0o444); err != nil {
			return err
		}
	}
	return nil
}

func (s *ClaudeInjectService) writeCompose(dataDir, hostDir string, deployment ClaudeInjectDeployment, spec ClaudeInjectCreateSpec) error {
	homeVolume := "inject-" + deployment.ID + "-home"
	stateVolume := "inject-" + deployment.ID + "-state"
	internalNetwork := "inject-" + deployment.ID + "-internal"
	secrets := filepath.Join(hostDir, "secrets")
	autoSession := "0"
	// The pool worker is request-triggered, but its bootstrap turn is a
	// service-owned constant.  The caller's prompt must never become argv or
	// the first worker turn.
	lazyBootstrap := "0"
	autoRefresh := "1"
	if deployment.AuthKind == "setup-token" {
		// A setup token has no refresh token. Restore it from the container
		// volume on restart, but never start the OAuth refresh loop.
		autoRefresh = "0"
	}
	appEnvironment := map[string]string{
		"HOME":                       "/home/ci",
		"CLAUDE_CONFIG_DIR":          "/home/ci/.claude",
		"USER":                       "ci",
		"LOGNAME":                    "ci",
		"SHELL":                      "/bin/sh",
		"TERM":                       "xterm-256color",
		"TZ":                         deploymentTimezone(deployment),
		"LANG":                       "en_US.UTF-8",
		"LC_ALL":                     "en_US.UTF-8",
		"CC_MANAGEMENT_TOKEN_FILE":   "/run/secrets/management_token",
		"CC_CLIENT_API_KEY_FILE":     "/run/secrets/client_api_key",
		"CC_NATIVE_PUBLIC_KEY_FILE":  "/run/secrets/native_public_key",
		"CC_REQUIRED_OUTBOUND_PROXY": "http://egress:3128",
		"CC_OAUTH_STORE_FILE":        "/home/ci/.claude-inject/oauth.json",
		"CC_OAUTH_RESTORE":           "1",
		"CC_OAUTH_AUTO_REFRESH":      autoRefresh,
		"CC_AUTO_SESSION":            autoSession,
		"CC_LAZY_BOOTSTRAP":          lazyBootstrap,
		"CC_BOOTSTRAP_TRANSPORT":     "argv",
		"HTTP_PROXY":                 "http://egress:3128",
		"HTTPS_PROXY":                "http://egress:3128",
		"ALL_PROXY":                  "http://egress:3128",
		"http_proxy":                 "http://egress:3128",
		"https_proxy":                "http://egress:3128",
		"NO_PROXY":                   "localhost,127.0.0.1,::1",
		"no_proxy":                   "localhost,127.0.0.1,::1",
		"CC_POOL_ENABLED":            "1",
		"CC_POOL_MAX_SESSIONS":       fmt.Sprintf("%d", spec.MaxSessions),
		"CC_POOL_MIN_READY":          "0",
		"CC_POOL_MAX_PENDING":        "5",
		"CC_POOL_CONFIG_ISOLATION":   "1",
		"CC_POOL_CONFIG_ROOT":        "/home/ci/.claude-slots",
		"CC_POOL_CONFIG_TEMPLATE":    "/home/ci/.claude-template",
		"CC_POOL_MAX_CONCURRENT":     fmt.Sprintf("%d", spec.MaxConcurrent),
		"CC_POOL_MAX_RPM":            fmt.Sprintf("%d", spec.MaxRPM),
		"CC_POOL_MAX_TPM":            fmt.Sprintf("%d", spec.MaxTPM),
		"CC_POOL_SESSION_TTL":        fmt.Sprintf("%d", spec.SessionTTL),
		"CC_POOL_COOLDOWN":           fmt.Sprintf("%d", spec.CooldownSeconds),
		"CC_POOL_MAX_RETRIES":        fmt.Sprintf("%d", spec.MaxRetries),
		"CC_SETTINGS_ENV_POLICY":     "deny",
		"CC_SYSTEM_OVERRIDE":         "append",
		"CC_TOOLS_POLICY":            "native-first",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
	}
	appVolumes := []string{
		homeVolume + ":/home/ci",
		stateVolume + ":/home/ci/.claude-inject",
		s.nativeSO + ":/app/claude-inject/inject.so:ro",
		s.slotTemplate + ":/home/ci/.claude-template:ro",
		filepath.Join(secrets, "management_token") + ":/run/secrets/management_token:ro",
		filepath.Join(secrets, "client_api_key") + ":/run/secrets/client_api_key:ro",
		filepath.Join(secrets, "native_public_key") + ":/run/secrets/native_public_key:ro",
	}
	if s.passwdFile != "" {
		appVolumes = append(appVolumes, filepath.Join(secrets, "passwd")+":/etc/passwd:ro")
	}
	if s.groupFile != "" {
		appVolumes = append(appVolumes, filepath.Join(secrets, "group")+":/etc/group:ro")
	}
	appImage := deployment.ImageRef
	if appImage == "" {
		appImage = deployment.Image
	}
	app := map[string]any{
		"image":          appImage,
		"pull_policy":    "never",
		"container_name": deployment.AppContainer,
		"hostname":       deploymentHostname(deployment),
		"restart":        "unless-stopped",
		"init":           true,
		"user":           "10001:10001",
		"read_only":      true,
		"cap_drop":       []string{"ALL"},
		"security_opt":   []string{"no-new-privileges:true"},
		"pids_limit":     256,
		"mem_limit":      "8g",
		"cpus":           2,
		"command": []string{"serve", "--host", "0.0.0.0", "--binary", "/opt/ci/claude",
			"--native-library", "/app/claude-inject/inject.so", "--setup-timeout", "120",
			"--worker-mode", "interactive", "--workspace-parent", "/home/ci/.claude-inject-workspaces"},
		"tmpfs":       []string{"/tmp:rw,nosuid,nodev,size=268435456"},
		"environment": appEnvironment,
		"env_file":    []string{filepath.Join(secrets, "native_license.env")},
		"volumes":     appVolumes,
		"networks":    []string{"internal"},
		"depends_on": map[string]any{
			"init":   map[string]any{"condition": "service_completed_successfully"},
			"egress": map[string]any{"condition": "service_healthy"},
		},
		"healthcheck": map[string]any{
			"test":         []string{"CMD", "python3", "-m", "deployment.healthcheck", "app"},
			"interval":     "15s",
			"timeout":      "5s",
			"retries":      3,
			"start_period": "10s",
		},
		"logging": map[string]any{"driver": "json-file", "options": map[string]string{"max-size": "5m", "max-file": "2"}},
	}
	egress := map[string]any{
		"image":          s.egressImage,
		"pull_policy":    "never",
		"container_name": deployment.EgressContainer,
		"restart":        "unless-stopped",
		"init":           true,
		"entrypoint":     []string{"python3", "-m", "deployment.egress"},
		"command": []string{"--config-file", "/run/secrets/socks_proxy_url",
			"--app-host", deployment.AppContainer, "--host", "egress-internal",
			"--management-host", "0.0.0.0"},
		"user":         "10001:10001",
		"read_only":    true,
		"cap_drop":     []string{"ALL"},
		"security_opt": []string{"no-new-privileges:true"},
		"pids_limit":   128,
		"mem_limit":    "128m",
		"cpus":         0.5,
		"environment":  map[string]string{"CC_EGRESS_HEALTH_HOST": "egress-internal"},
		"volumes":      []string{filepath.Join(secrets, "socks_proxy_url") + ":/run/secrets/socks_proxy_url:ro"},
		"networks":     map[string]any{"internal": map[string]any{"aliases": []string{"egress", "egress-internal"}}, "sub2api": map[string]any{"aliases": []string{"inject-" + deployment.ID + "-egress"}}},
		"healthcheck": map[string]any{
			"test":         []string{"CMD", "python3", "-m", "deployment.healthcheck", "egress"},
			"interval":     "15s",
			"timeout":      "5s",
			"retries":      3,
			"start_period": "5s",
		},
		"logging": map[string]any{"driver": "json-file", "options": map[string]string{"max-size": "5m", "max-file": "2"}},
	}
	initService := map[string]any{
		"image":          appImage,
		"pull_policy":    "never",
		"container_name": deployment.AppContainer + "-init",
		"restart":        "no",
		"user":           "0:0",
		"read_only":      true,
		"cap_drop":       []string{"ALL"},
		"cap_add":        []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"},
		"security_opt":   []string{"no-new-privileges:true"},
		"entrypoint":     []string{"/bin/sh", "-c"},
		"command":        []string{"mkdir -p /home/ci/.claude-inject && chmod 700 /home/ci/.claude-inject && chown -R 10001:10001 /home/ci"},
		"volumes":        []string{homeVolume + ":/home/ci", stateVolume + ":/home/ci/.claude-inject"},
		"networks":       []string{"internal"},
	}
	internalNetworkConfig := map[string]any{"name": internalNetwork, "internal": true}
	if deployment.NetworkSubnet != "" {
		internalNetworkConfig["ipam"] = map[string]any{
			"config": []any{
				map[string]any{"subnet": deployment.NetworkSubnet},
			},
		}
	}
	compose := map[string]any{
		"name":     deployment.Project,
		"services": map[string]any{"init": initService, "app": app, "egress": egress},
		"networks": map[string]any{
			"internal": internalNetworkConfig,
			"sub2api":  map[string]any{"external": true, "name": s.networkName},
		},
		"volumes": map[string]any{
			homeVolume:  map[string]any{"name": homeVolume},
			stateVolume: map[string]any{"name": stateVolume},
		},
	}
	data, err := yaml.Marshal(compose)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "compose.yaml"), data, 0o600)
}

func (s *ClaudeInjectService) compose(ctx context.Context, dataDir, project string, args ...string) ([]byte, error) {
	composePath := filepath.Join(dataDir, "compose.yaml")
	commandArgs := []string{"compose", "-p", project, "-f", composePath}
	commandArgs = append(commandArgs, args...)
	cmd := exec.CommandContext(ctx, s.composeBin, commandArgs...)
	if s.dockerHost != "" {
		cmd.Env = append(os.Environ(), "DOCKER_HOST="+s.dockerHost)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("docker compose %s: %w: %s", strings.Join(args, " "), err, truncateInjectLog(string(output)))
	}
	return output, nil
}

func truncateInjectLog(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 2000 {
		return value[len(value)-2000:]
	}
	return value
}

func (s *ClaudeInjectService) waitManagement(ctx context.Context, baseURL, managementToken string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		status, err := s.managementRequest(ctx, baseURL, managementToken, http.MethodGet, "/api/health", nil)
		if err == nil && status == http.StatusOK {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return errors.New("claude-inject management API did not become ready")
}

func (s *ClaudeInjectService) managementRequest(ctx context.Context, baseURL, token, method, path string, body any) (int, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = strings.NewReader(string(data))
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(baseURL, "/")+path, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, nil
}

func (s *ClaudeInjectService) managementJSON(ctx context.Context, baseURL, token, method, path string, body any) (map[string]any, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = strings.NewReader(string(data))
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(baseURL, "/")+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("claude-inject management returned %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("claude-inject management returned invalid JSON: %w", err)
	}
	return result, nil
}

func (s *ClaudeInjectService) AuthURL(ctx context.Context, account *Account, method string) (map[string]any, error) {
	deployment, err := deploymentFromAccount(account)
	if err != nil {
		return nil, err
	}
	if method == "" {
		method = "manual"
	}
	if method != "manual" {
		return nil, errors.New("only manual authorization is supported for container injection")
	}
	token, _ := account.Credentials["management_token"].(string)
	if token == "" {
		return nil, errors.New("claude-inject management token is missing")
	}
	result, err := s.managementJSON(ctx, deployment.ManagementURL, token, http.MethodPost, "/api/oauth/auth-url", map[string]any{"provider": "anthropic"})
	if err != nil {
		return nil, err
	}
	if url, _ := result["url"].(string); url != "" {
		result["auth_url"] = url
	}
	if state, _ := result["state"].(string); state != "" {
		result["session_id"] = state
	}
	return result, nil
}

func (s *ClaudeInjectService) SetupToken(ctx context.Context, account *Account, token, email string) (map[string]any, error) {
	deployment, err := deploymentFromAccount(account)
	if err != nil {
		return nil, err
	}
	if deployment.AuthKind != "setup-token" {
		return nil, errors.New("this deployment does not accept a Setup Token")
	}
	managementToken, _ := account.Credentials["management_token"].(string)
	if managementToken == "" {
		return nil, errors.New("claude-inject management token is missing")
	}
	body := map[string]any{"token": strings.TrimSpace(token)}
	if strings.TrimSpace(email) != "" {
		body["email"] = strings.TrimSpace(email)
	}
	return s.managementJSON(ctx, deployment.ManagementURL, managementToken, http.MethodPost, "/api/oauth/setup-token", body)
}

func (s *ClaudeInjectService) Exchange(ctx context.Context, account *Account, code string) (map[string]any, error) {
	deployment, err := deploymentFromAccount(account)
	if err != nil {
		return nil, err
	}
	token, _ := account.Credentials["management_token"].(string)
	if token == "" {
		return nil, errors.New("claude-inject management token is missing")
	}
	return s.managementJSON(ctx, deployment.ManagementURL, token, http.MethodPost, "/api/oauth/exchange", map[string]any{"code": code})
}

func (s *ClaudeInjectService) Finalize(ctx context.Context, account *Account) error {
	deployment, err := deploymentFromAccount(account)
	if err != nil {
		return err
	}
	token, _ := account.Credentials["management_token"].(string)
	if token == "" {
		return errors.New("claude-inject management token is missing")
	}
	if err := s.waitManagement(ctx, deployment.ManagementURL, token, 90*time.Second); err != nil {
		return err
	}
	status, err := s.managementJSON(ctx, deployment.ManagementURL, token, http.MethodGet, "/api/oauth/status", nil)
	if err != nil {
		return err
	}
	configured, _ := status["configured"].(bool)
	if !configured {
		return errors.New("container OAuth status is not configured")
	}
	return nil
}

func (s *ClaudeInjectService) Status(ctx context.Context, account *Account) (ClaudeInjectStatus, error) {
	deployment, err := deploymentFromAccount(account)
	if err != nil {
		return ClaudeInjectStatus{}, err
	}
	status := ClaudeInjectStatus{Deployment: deployment, App: "unknown", Egress: "unknown"}
	appInspect, _ := s.inspect(ctx, deployment.AppContainer)
	egressInspect, _ := s.inspect(ctx, deployment.EgressContainer)
	status.App = inspectHealth(appInspect)
	status.Egress = inspectHealth(egressInspect)
	token, _ := account.Credentials["management_token"].(string)
	if token != "" {
		health, err := s.managementJSON(ctx, deployment.ManagementURL, token, http.MethodGet, "/api/health", nil)
		if err == nil {
			status.Ready, _ = health["ready"].(bool)
			status.NativeReady, _ = health["native_authorization_verified"].(bool)
		}
		oauthStatus, err := s.managementJSON(ctx, deployment.ManagementURL, token, http.MethodGet, "/api/oauth/status", nil)
		if err == nil {
			status.AuthConfigured, _ = oauthStatus["configured"].(bool)
			status.AuthEmail, _ = oauthStatus["email"].(string)
			if exp, ok := oauthStatus["expires_at"].(float64); ok {
				status.AuthExpiresAt = int64(exp)
			}
			status.Email = status.AuthEmail
		}
	}
	return status, nil
}

func (s *ClaudeInjectService) inspect(ctx context.Context, container string) (map[string]any, error) {
	cmd := exec.CommandContext(ctx, s.composeBin, "inspect", container)
	if s.dockerHost != "" {
		cmd.Env = append(os.Environ(), "DOCKER_HOST="+s.dockerHost)
	}
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := json.Unmarshal(data, &rows); err != nil || len(rows) == 0 {
		return nil, errors.New("container inspect failed")
	}
	return rows[0], nil
}

func inspectHealth(row map[string]any) string {
	if row == nil {
		return "missing"
	}
	if state, ok := row["State"].(map[string]any); ok {
		if health, ok := state["Health"].(map[string]any); ok {
			if status, ok := health["Status"].(string); ok {
				return status
			}
		}
		if status, ok := state["Status"].(string); ok {
			return status
		}
	}
	return "unknown"
}

// RebindProxy switches one deployment to a new SOCKS proxy.  The secret file
// is the source of truth: the egress process reads it only at startup, so the
// switch is a secret write followed by an egress recreate and an app restart.
// The old secret is restored if any step fails.
func (s *ClaudeInjectService) RebindProxy(ctx context.Context, account *Account, proxy *Proxy) (ClaudeInjectDeployment, error) {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()

	deployment, err := deploymentFromAccount(account)
	if err != nil {
		return deployment, err
	}
	if proxy == nil || (proxy.Protocol != "socks5" && proxy.Protocol != "socks5h") ||
		!proxy.IsActive() || proxy.IsExpired(time.Now()) {
		return deployment, errors.New("selected SOCKS proxy is not active")
	}
	token, _ := account.Credentials["management_token"].(string)
	if token == "" {
		return deployment, errors.New("claude-inject management token is missing")
	}
	secretPath := filepath.Join(s.dataDir, deployment.ID, "secrets", "socks_proxy_url")
	oldSecret, err := os.ReadFile(secretPath)
	if err != nil {
		return deployment, fmt.Errorf("read current egress secret: %w", err)
	}
	dataDir := filepath.Join(s.dataDir, deployment.ID)

	// Stop the app before touching egress so in-flight streams fail closed
	// instead of racing a proxy change.
	if _, err := s.compose(ctx, dataDir, deployment.Project, "stop", "app"); err != nil {
		return deployment, err
	}
	restore := func(cleanupCtx context.Context) error {
		if err := writeInjectSecret(secretPath, string(oldSecret)); err != nil {
			return err
		}
		if _, err := s.compose(cleanupCtx, dataDir, deployment.Project, "up", "-d", "--force-recreate", "egress"); err != nil {
			return err
		}
		if err := s.waitHealthy(cleanupCtx, deployment.EgressContainer, 90*time.Second); err != nil {
			return err
		}
		if _, err := s.compose(cleanupCtx, dataDir, deployment.Project, "up", "-d", "--force-recreate", "app"); err != nil {
			return err
		}
		return s.waitManagement(cleanupCtx, deployment.ManagementURL, token, 90*time.Second)
	}
	fail := func(cause error) (ClaudeInjectDeployment, error) {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		if rollbackErr := restore(cleanupCtx); rollbackErr != nil {
			return deployment, fmt.Errorf("switch inject proxy: %w; restore failed: %v", cause, rollbackErr)
		}
		return deployment, fmt.Errorf("switch inject proxy: %w", cause)
	}

	if err := writeInjectSecret(secretPath, proxy.URL()); err != nil {
		return fail(err)
	}
	if _, err := s.compose(ctx, dataDir, deployment.Project, "up", "-d", "--force-recreate", "egress"); err != nil {
		return fail(err)
	}
	if err := s.waitHealthy(ctx, deployment.EgressContainer, 90*time.Second); err != nil {
		return fail(err)
	}
	if _, err := s.compose(ctx, dataDir, deployment.Project, "up", "-d", "--force-recreate", "app"); err != nil {
		return fail(err)
	}
	if err := s.waitManagement(ctx, deployment.ManagementURL, token, 90*time.Second); err != nil {
		return fail(err)
	}

	deployment.ProxyID = proxy.ID
	deployment.ProxyName = proxy.Name
	deployment.ProxyProtocol = proxy.Protocol
	deployment.ProxyHost = proxy.Host
	deployment.ProxyPort = proxy.Port
	deployment.UpdatedAt = time.Now().Unix()
	deployment.LastError = ""
	return deployment, nil
}

func writeInjectSecret(path, value string) error {
	dir := filepath.Dir(path)
	info, statErr := os.Stat(path)
	tmp, err := os.CreateTemp(dir, ".socks_proxy_url-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	defer cleanup()
	if _, err := io.WriteString(tmp, strings.TrimSpace(value)+"\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o444); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if statErr == nil {
		_ = os.Chmod(tmpName, info.Mode().Perm())
		if owner, ok := info.Sys().(*syscall.Stat_t); ok {
			// Best-effort: container reads the file as 0444 regardless.
			_ = os.Chown(tmpName, int(owner.Uid), int(owner.Gid))
		}
	}
	return os.Rename(tmpName, path)
}

func (s *ClaudeInjectService) waitHealthy(ctx context.Context, container string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if row, err := s.inspect(ctx, container); err == nil && inspectHealth(row) == "healthy" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("container %s did not become healthy", container)
}

func (s *ClaudeInjectService) Restart(ctx context.Context, account *Account) error {
	deployment, err := deploymentFromAccount(account)
	if err != nil {
		return err
	}
	_, err = s.compose(ctx, filepath.Join(s.dataDir, deployment.ID), deployment.Project, "restart", "app")
	return err
}

func (s *ClaudeInjectService) Update(ctx context.Context, deployment *ClaudeInjectDeployment, imageTag, cliVersion string) error {
	if deployment == nil {
		return errors.New("inject deployment is required")
	}
	image, err := s.resolveImage(imageTag)
	if err != nil {
		return err
	}
	imageRef, imageDigest, err := s.resolveImageRef(image.Tag)
	if err != nil {
		return err
	}
	deployment.Image = image.Tag
	deployment.ImageRef = imageRef
	deployment.ImageDigest = imageDigest
	deployment.CLIVersion = image.CLIVersion
	if cliVersion != "" {
		deployment.CLIVersion = cliVersion
	}
	// Rebuild from the current compose content so secrets and volumes keep
	// their paths, then replace only the image line.
	path := filepath.Join(s.dataDir, deployment.ID, "compose.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return err
	}
	services, ok := parsed["services"].(map[string]any)
	if !ok {
		return errors.New("inject compose file has no services")
	}
	app, ok := services["app"].(map[string]any)
	if !ok {
		return errors.New("inject compose file has no app service")
	}
	app["image"] = imageRef
	// Existing inject stacks must receive the same process/memory policy as
	// newly-created stacks during an in-place version update.
	app["mem_limit"] = "8g"
	if environment, ok := app["environment"].(map[string]any); ok {
		environment["CC_POOL_MAX_PENDING"] = "5"
		environment["CC_LAZY_BOOTSTRAP"] = "0"
		environment["CC_BOOTSTRAP_TRANSPORT"] = "argv"
	}
	if initService, ok := services["init"].(map[string]any); ok {
		initService["image"] = imageRef
	}
	newData, err := yaml.Marshal(parsed)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(newData), 0o600); err != nil {
		return err
	}
	_, err = s.compose(ctx, filepath.Join(s.dataDir, deployment.ID), deployment.Project, "up", "-d", "--remove-orphans")
	return err
}

func (s *ClaudeInjectService) Delete(ctx context.Context, deployment ClaudeInjectDeployment, keepVolumes bool) error {
	if !s.Enabled() {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	dataDir := filepath.Join(s.dataDir, deployment.ID)
	args := []string{"down", "--remove-orphans"}
	if !keepVolumes {
		args = append(args, "-v")
	}
	if _, err := s.compose(cleanupCtx, dataDir, deployment.Project, args...); err != nil {
		return err
	}
	if s.subnets != nil {
		if err := s.subnets.Release(deployment.ID); err != nil {
			return err
		}
	}
	if !keepVolumes {
		_ = os.RemoveAll(dataDir)
	}
	return nil
}
