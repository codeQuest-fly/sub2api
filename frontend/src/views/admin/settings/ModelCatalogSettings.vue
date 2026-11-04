<template>
  <div class="space-y-5">
    <div class="rounded-xl border border-gray-200 bg-white p-5 dark:border-dark-600 dark:bg-dark-700">
      <div class="mb-1 text-base font-semibold text-gray-900 dark:text-white">
        {{ t('admin.settings.modelCatalog.title') }}
      </div>
      <p class="text-sm text-gray-500 dark:text-gray-400">
        {{ t('admin.settings.modelCatalog.description') }}
      </p>
    </div>

    <div
      v-if="modelCatalog.error"
      class="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-700 dark:border-amber-800 dark:bg-amber-950/20 dark:text-amber-300"
    >
      {{ t('admin.settings.modelCatalog.loadFailed') }}: {{ modelCatalog.error }}
    </div>

    <div class="rounded-xl border border-gray-200 bg-white p-5 dark:border-dark-600 dark:bg-dark-700">
      <div class="grid gap-4 md:grid-cols-2">
        <div>
          <label class="mb-1.5 block text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t('admin.settings.modelCatalog.platform') }}
          </label>
          <select v-model="activePlatform" class="input w-full">
            <option v-for="item in platformOptions" :key="item.value" :value="item.value">
              {{ item.label }}
            </option>
          </select>
        </div>

        <div>
          <label class="mb-1.5 block text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t('admin.settings.modelCatalog.mode') }}
          </label>
          <select v-model="mode" class="input w-full">
            <option value="append">{{ t('admin.settings.modelCatalog.append') }}</option>
            <option value="replace">{{ t('admin.settings.modelCatalog.replace') }}</option>
          </select>
        </div>
      </div>

      <div class="mt-3 text-xs text-gray-500 dark:text-gray-400">
        <template v-if="mode === 'append'">
          {{ t('admin.settings.modelCatalog.appendHint') }}
        </template>
        <template v-else>
          {{ t('admin.settings.modelCatalog.replaceHint') }}
        </template>
      </div>

      <div class="mt-4">
        <div class="mb-1.5 flex items-center justify-between gap-3">
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t('admin.settings.modelCatalog.models') }}
          </label>
          <button type="button" class="text-xs text-primary-600 hover:underline" @click="copyEffective">
            {{ t('admin.settings.modelCatalog.copyEffective') }}
          </button>
        </div>
        <textarea
          v-model="modelsText"
          rows="12"
          spellcheck="false"
          class="input w-full font-mono text-xs"
          :placeholder="t('admin.settings.modelCatalog.modelsPlaceholder')"
        />
        <div class="mt-1.5 flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
          <span>{{ t('admin.settings.modelCatalog.linesHint') }}</span>
          <span>{{ t('admin.settings.modelCatalog.effectiveCount', { count: effectiveModels.length }) }}</span>
        </div>
        <div v-if="replaceEmpty" class="mt-2 text-xs text-red-600 dark:text-red-400">
          {{ t('admin.settings.modelCatalog.emptyReplace') }}
        </div>
      </div>

      <div class="mt-5 flex flex-wrap gap-2">
        <button type="button" class="btn btn-primary" :disabled="saving || replaceEmpty" @click="save">
          {{ saving ? t('admin.settings.modelCatalog.saving') : t('admin.settings.modelCatalog.save') }}
        </button>
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="resetCurrent">
          {{ t('admin.settings.modelCatalog.resetCurrent') }}
        </button>
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="resetAll">
          {{ t('admin.settings.modelCatalog.resetAll') }}
        </button>
      </div>

      <div v-if="message" :class="['mt-3 text-sm', message.type === 'success' ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400']">
        {{ message.text }}
      </div>
    </div>

    <div class="rounded-xl border border-gray-200 bg-white p-5 dark:border-dark-600 dark:bg-dark-700">
      <div class="mb-3 text-sm font-medium text-gray-900 dark:text-white">
        {{ t('admin.settings.modelCatalog.preview') }}
      </div>
      <div class="flex max-h-64 flex-wrap gap-1.5 overflow-auto">
        <span
          v-for="model in effectiveModels"
          :key="model"
          class="rounded bg-gray-100 px-2 py-1 font-mono text-xs text-gray-700 dark:bg-dark-600 dark:text-gray-300"
        >
          {{ model }}
        </span>
        <span v-if="effectiveModels.length === 0" class="text-xs text-gray-500">
          {{ t('admin.settings.modelCatalog.noModels') }}
        </span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useModelCatalog } from '@/composables/useModelCatalog'
import { getModelsByPlatform } from '@/composables/useModelWhitelist'
import type { ModelCatalog, ModelCatalogMode } from '@/api/admin/settings'

const { t } = useI18n()
const modelCatalog = useModelCatalog()

const activePlatform = ref('anthropic')
const mode = ref<ModelCatalogMode>('append')
const modelsText = ref('')
const saving = ref(false)
const message = ref<{ type: 'success' | 'error'; text: string } | null>(null)

const platformOptions = computed(() => [
  { value: 'anthropic', label: t('admin.settings.modelCatalog.platforms.anthropic') },
  { value: 'openai', label: t('admin.settings.modelCatalog.platforms.openai') },
  { value: 'gemini', label: t('admin.settings.modelCatalog.platforms.gemini') },
  { value: 'antigravity', label: t('admin.settings.modelCatalog.platforms.antigravity') },
  { value: 'grok', label: t('admin.settings.modelCatalog.platforms.grok') },
  { value: 'kimi', label: t('admin.settings.modelCatalog.platforms.kimi') },
  { value: 'zhipu', label: t('admin.settings.modelCatalog.platforms.zhipu') },
  { value: 'deepseek', label: t('admin.settings.modelCatalog.platforms.deepseek') }
])

const effectiveModels = computed(() => modelCatalog.modelsForPlatform(activePlatform.value))
const parsedModels = computed(() => {
  const seen = new Set<string>()
  for (const value of modelsText.value.split(/[\n,]+/)) {
    const model = value.trim()
    if (model) seen.add(model)
  }
  return [...seen]
})
const replaceEmpty = computed(() => mode.value === 'replace' && parsedModels.value.length === 0)

const syncFromCatalog = () => {
  const platforms = modelCatalog.catalog.platforms ?? {}
  const override = platforms[activePlatform.value]
  mode.value = override?.mode === 'replace' ? 'replace' : 'append'
  modelsText.value = override?.models?.join('\n') ?? ''
}

const save = async () => {
  if (replaceEmpty.value) return
  saving.value = true
  message.value = null
  try {
    const platforms = { ...(modelCatalog.catalog.platforms ?? {}) }
    if (mode.value === 'append' && parsedModels.value.length === 0) {
      delete platforms[activePlatform.value]
    } else {
      platforms[activePlatform.value] = {
        mode: mode.value,
        models: parsedModels.value
      }
    }
    const next: ModelCatalog = {
      version: 1,
      platforms
    }
    await modelCatalog.save(next)
    syncFromCatalog()
    message.value = { type: 'success', text: t('admin.settings.modelCatalog.saved') }
  } catch (err) {
    message.value = {
      type: 'error',
      text: err instanceof Error ? err.message : t('admin.settings.modelCatalog.saveFailed')
    }
  } finally {
    saving.value = false
  }
}

const resetCurrent = async () => {
  saving.value = true
  message.value = null
  try {
    const platforms = { ...(modelCatalog.catalog.platforms ?? {}) }
    delete platforms[activePlatform.value]
    await modelCatalog.save({ version: 1, platforms })
    syncFromCatalog()
    message.value = { type: 'success', text: t('admin.settings.modelCatalog.resetCurrentDone') }
  } catch (err) {
    message.value = {
      type: 'error',
      text: err instanceof Error ? err.message : t('admin.settings.modelCatalog.saveFailed')
    }
  } finally {
    saving.value = false
  }
}

const resetAll = async () => {
  if (!window.confirm(t('admin.settings.modelCatalog.resetAllConfirm'))) return
  saving.value = true
  message.value = null
  try {
    await modelCatalog.reset()
    syncFromCatalog()
    message.value = { type: 'success', text: t('admin.settings.modelCatalog.resetAllDone') }
  } catch (err) {
    message.value = {
      type: 'error',
      text: err instanceof Error ? err.message : t('admin.settings.modelCatalog.saveFailed')
    }
  } finally {
    saving.value = false
  }
}

const copyEffective = () => {
  modelsText.value = getModelsByPlatform(activePlatform.value).join('\n')
  message.value = { type: 'success', text: t('admin.settings.modelCatalog.copied') }
}

watch(activePlatform, syncFromCatalog)
watch(() => modelCatalog.catalog, syncFromCatalog, { deep: true })

onMounted(async () => {
  await modelCatalog.ensureLoaded()
  syncFromCatalog()
})
</script>
