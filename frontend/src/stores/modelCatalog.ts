import { defineStore } from 'pinia'
import { ref } from 'vue'
import { adminAPI } from '@/api'
import type { ModelCatalog } from '@/api/admin/settings'
import {
  getModelsByPlatformWithOverrides,
  setModelCatalogOverrides
} from '@/composables/useModelWhitelist'

const emptyCatalog = (): ModelCatalog => ({
  version: 1,
  platforms: {}
})

export const useModelCatalogStore = defineStore('modelCatalog', () => {
  const catalog = ref<ModelCatalog>(emptyCatalog())
  const loaded = ref(false)
  const loading = ref(false)
  const error = ref<string | null>(null)
  let inflight: Promise<void> | null = null

  async function ensureLoaded(force = false): Promise<void> {
    if (loaded.value && !force) return
    if (inflight) return inflight

    loading.value = true
    inflight = (async () => {
      try {
        const data = await adminAPI.settings.getModelCatalog()
        catalog.value = data && typeof data === 'object' ? data : emptyCatalog()
        setModelCatalogOverrides(catalog.value.platforms)
        error.value = null
      } catch (err) {
        // The built-in catalog remains usable when settings are unavailable.
        catalog.value = emptyCatalog()
        setModelCatalogOverrides({})
        error.value = err instanceof Error ? err.message : String(err)
        console.warn('[modelCatalog] failed to load overrides; using built-in catalog:', err)
      } finally {
        loaded.value = true
        loading.value = false
        inflight = null
      }
    })()
    return inflight
  }

  async function save(next: ModelCatalog): Promise<ModelCatalog> {
    const updated = await adminAPI.settings.updateModelCatalog(next)
    catalog.value = updated && typeof updated === 'object' ? updated : emptyCatalog()
    setModelCatalogOverrides(catalog.value.platforms)
    loaded.value = true
    error.value = null
    return catalog.value
  }

  async function reset(): Promise<void> {
    await adminAPI.settings.resetModelCatalog()
    catalog.value = emptyCatalog()
    setModelCatalogOverrides({})
    loaded.value = true
    error.value = null
  }

  function modelsForPlatform(platform: string): string[] {
    // Reading catalog here makes callers' computed values track settings changes.
    return getModelsByPlatformWithOverrides(platform, catalog.value.platforms)
  }

  return {
    catalog,
    loaded,
    loading,
    error,
    ensureLoaded,
    save,
    reset,
    modelsForPlatform
  }
})
