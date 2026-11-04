package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type modelCatalogSettingRepoStub struct {
	values    map[string]string
	setErr    error
	deleteErr error
}

func (s *modelCatalogSettingRepoStub) Get(context.Context, string) (*Setting, error) {
	panic("unexpected Get call")
}

func (s *modelCatalogSettingRepoStub) GetValue(context.Context, string) (string, error) {
	panic("unexpected GetValue call")
}

func (s *modelCatalogSettingRepoStub) Set(_ context.Context, key, value string) error {
	if s.setErr != nil {
		return s.setErr
	}
	if s.values == nil {
		s.values = map[string]string{}
	}
	s.values[key] = value
	return nil
}

func (s *modelCatalogSettingRepoStub) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	result := map[string]string{}
	for _, key := range keys {
		if value, ok := s.values[key]; ok {
			result[key] = value
		}
	}
	return result, nil
}

func (s *modelCatalogSettingRepoStub) SetMultiple(context.Context, map[string]string) error {
	panic("unexpected SetMultiple call")
}

func (s *modelCatalogSettingRepoStub) GetAll(context.Context) (map[string]string, error) {
	panic("unexpected GetAll call")
}

func (s *modelCatalogSettingRepoStub) Delete(_ context.Context, key string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.values, key)
	return nil
}

func TestModelCatalogAppendRoundTripAndAliases(t *testing.T) {
	repo := &modelCatalogSettingRepoStub{}
	svc := &SettingService{settingRepo: repo}

	updated, err := svc.UpdateModelCatalog(context.Background(), ModelCatalog{
		Platforms: map[string]ModelCatalogPlatform{
			"claude": {
				Mode:   ModelCatalogModeAppend,
				Models: []string{"claude-haiku-5-5", "claude-haiku-5-5", "claude-opus-5-5"},
			},
			"xai": {
				Mode:   ModelCatalogModeReplace,
				Models: []string{"grok-4.6"},
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, modelCatalogVersion, updated.Version)
	require.Equal(t, ModelCatalogModeAppend, updated.Platforms[PlatformAnthropic].Mode)
	require.Equal(t, []string{"claude-haiku-5-5", "claude-opus-5-5"}, updated.Platforms[PlatformAnthropic].Models)
	require.Equal(t, ModelCatalogModeReplace, updated.Platforms[PlatformGrok].Mode)

	got, err := svc.GetModelCatalog(context.Background())
	require.NoError(t, err)
	require.Equal(t, updated.Platforms, got.Platforms)
	require.NotEmpty(t, got.UpdatedAt)
}

func TestModelCatalogReplaceRequiresModels(t *testing.T) {
	svc := &SettingService{settingRepo: &modelCatalogSettingRepoStub{}}
	_, err := svc.UpdateModelCatalog(context.Background(), ModelCatalog{
		Platforms: map[string]ModelCatalogPlatform{
			"anthropic": {Mode: ModelCatalogModeReplace},
		},
	})
	require.ErrorContains(t, err, "replace mode requires at least one model")
}

func TestModelCatalogRejectsUnknownPlatformAndInvalidModel(t *testing.T) {
	svc := &SettingService{settingRepo: &modelCatalogSettingRepoStub{}}

	_, err := svc.UpdateModelCatalog(context.Background(), ModelCatalog{
		Platforms: map[string]ModelCatalogPlatform{
			"unknown": {Mode: ModelCatalogModeAppend, Models: []string{"x"}},
		},
	})
	require.ErrorContains(t, err, "unsupported model catalog platform")

	_, err = svc.UpdateModelCatalog(context.Background(), ModelCatalog{
		Platforms: map[string]ModelCatalogPlatform{
			"anthropic": {Mode: ModelCatalogModeAppend, Models: []string{"bad model"}},
		},
	})
	require.ErrorContains(t, err, "invalid model id")
}

func TestModelCatalogGetInvalidStorageFallsBackToEmpty(t *testing.T) {
	repo := &modelCatalogSettingRepoStub{values: map[string]string{
		SettingKeyModelCatalogOverrides: `{"version":1,"platforms":{"anthropic":{"mode":"replace","models":[]}}}`,
	}}
	svc := &SettingService{settingRepo: repo}

	got, err := svc.GetModelCatalog(context.Background())
	require.NoError(t, err)
	require.Equal(t, modelCatalogVersion, got.Version)
	require.Empty(t, got.Platforms)
}

func TestModelCatalogUpdatePropagatesStorageError(t *testing.T) {
	repo := &modelCatalogSettingRepoStub{setErr: errors.New("write failed")}
	svc := &SettingService{settingRepo: repo}

	_, err := svc.UpdateModelCatalog(context.Background(), ModelCatalog{
		Platforms: map[string]ModelCatalogPlatform{
			"anthropic": {Mode: ModelCatalogModeAppend, Models: []string{"claude-haiku-5-5"}},
		},
	})
	require.ErrorContains(t, err, "write failed")
}
