package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
)

const (
	ModelCatalogModeAppend  = "append"
	ModelCatalogModeReplace = "replace"

	modelCatalogVersion              = 1
	modelCatalogMaxBytes             = 64 * 1024
	modelCatalogMaxModelsPerPlatform = 500
	modelCatalogMaxModelIDLength     = 128
)

var modelCatalogModelIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]*\*?$`)

// modelCatalogPlatforms mirrors the platform keys supported by the built-in
// frontend catalog. Account-editing platforms are the first eight; the rest
// are legacy/generic provider lists that can still be customized.
var modelCatalogPlatforms = []string{
	PlatformAnthropic,
	PlatformOpenAI,
	PlatformGemini,
	PlatformAntigravity,
	PlatformGrok,
	PlatformKimi,
	PlatformZhipu,
	PlatformDeepseek,
	"qwen",
	"mistral",
	"meta",
	"cohere",
	"yi",
	"doubao",
	"minimax",
	"baidu",
	"spark",
	"hunyuan",
	"perplexity",
}

// ModelCatalogPlatform is one platform's override of the frontend built-in
// model catalog. append keeps the built-in list and adds Models; replace
// ignores the built-in list and uses Models as the complete list.
type ModelCatalogPlatform struct {
	Mode   string   `json:"mode"`
	Models []string `json:"models"`
}

// ModelCatalog is the persisted, versioned model catalog override document.
// An empty Platforms map means "use the frontend built-in catalog as-is".
type ModelCatalog struct {
	Version   int                             `json:"version"`
	Platforms map[string]ModelCatalogPlatform `json:"platforms"`
	UpdatedAt string                          `json:"updated_at,omitempty"`
}

// GetModelCatalog returns the persisted overrides. Missing or invalid storage
// falls back to an empty override document so the account UI remains usable.
func (s *SettingService) GetModelCatalog(ctx context.Context) (ModelCatalog, error) {
	if s == nil || s.settingRepo == nil {
		return emptyModelCatalog(), fmt.Errorf("setting repository is not configured")
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyModelCatalogOverrides})
	if err != nil {
		return ModelCatalog{}, err
	}
	raw := strings.TrimSpace(values[SettingKeyModelCatalogOverrides])
	if raw == "" {
		return emptyModelCatalog(), nil
	}
	var catalog ModelCatalog
	if err := json.Unmarshal([]byte(raw), &catalog); err != nil {
		slog.Warn("model catalog setting is invalid; falling back to built-in catalog", "error", err)
		return emptyModelCatalog(), nil
	}
	normalized, err := normalizeModelCatalog(catalog)
	if err != nil {
		slog.Warn("model catalog setting failed validation; falling back to built-in catalog", "error", err)
		return emptyModelCatalog(), nil
	}
	return normalized, nil
}

// UpdateModelCatalog validates and persists the full override document.
func (s *SettingService) UpdateModelCatalog(ctx context.Context, catalog ModelCatalog) (ModelCatalog, error) {
	if s == nil || s.settingRepo == nil {
		return ModelCatalog{}, fmt.Errorf("setting repository is not configured")
	}
	normalized, err := normalizeModelCatalog(catalog)
	if err != nil {
		return ModelCatalog{}, err
	}
	normalized.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	payload, err := json.Marshal(normalized)
	if err != nil {
		return ModelCatalog{}, fmt.Errorf("marshal model catalog: %w", err)
	}
	if len(payload) > modelCatalogMaxBytes {
		return ModelCatalog{}, fmt.Errorf("model catalog exceeds %d bytes", modelCatalogMaxBytes)
	}
	if err := s.settingRepo.Set(ctx, SettingKeyModelCatalogOverrides, string(payload)); err != nil {
		return ModelCatalog{}, err
	}
	return normalized, nil
}

// ResetModelCatalog removes all overrides, restoring the built-in catalog.
func (s *SettingService) ResetModelCatalog(ctx context.Context) error {
	if s == nil || s.settingRepo == nil {
		return fmt.Errorf("setting repository is not configured")
	}
	return s.settingRepo.Delete(ctx, SettingKeyModelCatalogOverrides)
}

func emptyModelCatalog() ModelCatalog {
	return ModelCatalog{
		Version:   modelCatalogVersion,
		Platforms: map[string]ModelCatalogPlatform{},
	}
}

func normalizeModelCatalog(input ModelCatalog) (ModelCatalog, error) {
	version := input.Version
	if version == 0 {
		version = modelCatalogVersion
	}
	if version != modelCatalogVersion {
		return ModelCatalog{}, fmt.Errorf("unsupported model catalog version: %d", version)
	}

	output := emptyModelCatalog()
	output.UpdatedAt = strings.TrimSpace(input.UpdatedAt)

	for rawPlatform, entry := range input.Platforms {
		platform, ok := canonicalModelCatalogPlatform(rawPlatform)
		if !ok {
			return ModelCatalog{}, fmt.Errorf("unsupported model catalog platform: %s", rawPlatform)
		}
		if _, exists := output.Platforms[platform]; exists {
			return ModelCatalog{}, fmt.Errorf("duplicate model catalog platform: %s", platform)
		}

		mode := strings.ToLower(strings.TrimSpace(entry.Mode))
		if mode == "" {
			mode = ModelCatalogModeAppend
		}
		if mode != ModelCatalogModeAppend && mode != ModelCatalogModeReplace {
			return ModelCatalog{}, fmt.Errorf("unsupported model catalog mode for %s: %s", platform, entry.Mode)
		}

		models, err := normalizeModelCatalogModels(entry.Models)
		if err != nil {
			return ModelCatalog{}, fmt.Errorf("%s: %w", platform, err)
		}
		if mode == ModelCatalogModeReplace && len(models) == 0 {
			return ModelCatalog{}, fmt.Errorf("%s: replace mode requires at least one model", platform)
		}
		if len(models) > modelCatalogMaxModelsPerPlatform {
			return ModelCatalog{}, fmt.Errorf("%s: at most %d models are allowed", platform, modelCatalogMaxModelsPerPlatform)
		}
		if len(models) == 0 {
			continue
		}
		output.Platforms[platform] = ModelCatalogPlatform{Mode: mode, Models: models}
	}

	payload, err := json.Marshal(output)
	if err != nil {
		return ModelCatalog{}, fmt.Errorf("marshal model catalog: %w", err)
	}
	if len(payload) > modelCatalogMaxBytes {
		return ModelCatalog{}, fmt.Errorf("model catalog exceeds %d bytes", modelCatalogMaxBytes)
	}
	return output, nil
}

func normalizeModelCatalogModels(raw []string) ([]string, error) {
	models := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		model := strings.TrimSpace(value)
		if model == "" {
			continue
		}
		if len(model) > modelCatalogMaxModelIDLength {
			return nil, fmt.Errorf("model id is longer than %d characters", modelCatalogMaxModelIDLength)
		}
		if !modelCatalogModelIDPattern.MatchString(model) {
			return nil, fmt.Errorf("invalid model id: %s", model)
		}
		if _, exists := seen[model]; exists {
			continue
		}
		seen[model] = struct{}{}
		models = append(models, model)
	}
	return models, nil
}

func canonicalModelCatalogPlatform(raw string) (string, bool) {
	platform := strings.ToLower(strings.TrimSpace(raw))
	switch platform {
	case "claude":
		platform = PlatformAnthropic
	case "xai":
		platform = PlatformGrok
	case "moonshot":
		platform = PlatformKimi
	}
	for _, allowed := range modelCatalogPlatforms {
		if platform == allowed {
			return platform, true
		}
	}
	return "", false
}
