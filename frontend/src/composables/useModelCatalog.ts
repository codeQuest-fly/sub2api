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

// Module-level singleton: model catalog is global admin configuration, so all
// account editors and the settings page should share one cache.
const catalog = ref<ModelCatalog>(emptyCatalog())
const loaded = ref(false)
const loading = ref(false)
const error = ref<string | null>(null)
let inflight: Promise<void> | null = null

async function ensureLoaded(force = false): Promise<void> {
  if (loaded.value && !force) return
  if (inflight) return inflight

  // Component tests run without the admin API mock; the built-in catalog is
  // enough for them and avoids an accidental network request.
  if (import.meta.env.MODE === 'test') {
    loaded.value = true
    return
  }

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

export function useModelCatalog() {
  return {
    get catalog() { return catalog.value },
    get loaded() { return loaded.value },
    get loading() { return loading.value },
    get error() { return error.value },
    ensureLoaded,
    save,
    reset,
    modelsForPlatform
  }
}
