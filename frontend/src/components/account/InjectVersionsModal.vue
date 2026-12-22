<template>
  <BaseDialog :show="show" title="claude-inject 版本管理" width="extra-wide" @close="emit('close')">
    <div class="space-y-4">
      <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-600">
        <div class="mb-3 text-sm font-medium text-gray-900 dark:text-white">登记新版本</div>
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="text-xs text-gray-500">镜像 tag
            <input v-model="newImage" class="input mt-1 font-mono text-xs" placeholder="claude-inject-reconstructed:..." />
          </label>
          <label class="text-xs text-gray-500">展示名称
            <input v-model="newLabel" class="input mt-1" placeholder="例如 2.1.300-r7" />
          </label>
          <label class="text-xs text-gray-500">CLI 版本
            <input v-model="newCLI" class="input mt-1" placeholder="2.1.300" />
          </label>
          <label class="text-xs text-gray-500">备注
            <input v-model="newNotes" class="input mt-1" placeholder="封号批次、变更说明" />
          </label>
        </div>
        <button class="btn btn-primary mt-3" :disabled="saving || !newImage.trim()" @click="addVersion">
          {{ saving ? '解析 digest 中…' : '登记并固定 digest' }}
        </button>
      </div>

      <div v-if="loading" class="py-6 text-center text-sm text-gray-500">正在读取版本目录…</div>
      <div v-else class="space-y-2">
        <div v-for="version in versions" :key="version.id || version.tag" class="rounded-xl border border-gray-200 p-3 dark:border-dark-600">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-medium text-gray-900 dark:text-white">{{ version.label || version.cli_version || version.tag }}</span>
                <span class="rounded-full px-2 py-0.5 text-[10px]" :class="statusClass(version.status)">{{ version.status || 'active' }}</span>
                <span v-if="version.is_default" class="rounded-full bg-blue-100 px-2 py-0.5 text-[10px] text-blue-700">默认</span>
              </div>
              <div class="mt-1 break-all font-mono text-xs text-gray-500">{{ version.tag }}</div>
              <div v-if="version.image_digest" class="mt-1 break-all font-mono text-[10px] text-gray-400">{{ version.image_digest }}</div>
              <div v-if="version.notes" class="mt-1 text-xs text-amber-600 dark:text-amber-400">{{ version.notes }}</div>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <select :value="version.status || 'active'" class="input w-auto text-xs" @change="setStatus(version, ($event.target as HTMLSelectElement).value)">
                <option value="active">active</option>
                <option value="deprecated">deprecated</option>
                <option value="banned">banned</option>
              </select>
              <button v-if="!version.is_default" class="btn btn-secondary text-xs" @click="setDefault(version)">设为默认</button>
              <button class="btn btn-secondary text-xs" @click="refreshDigest(version)">刷新 digest</button>
            </div>
          </div>
        </div>
        <div v-if="versions.length === 0" class="py-6 text-center text-sm text-gray-500">还没有版本，请先登记。</div>
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400">账号 extra.inject 会保存 image/digest/cli_version；封号排查时可按账号当前版本对照这里的备注和状态。</p>
    </div>
    <template #footer>
      <button class="btn btn-secondary" @click="emit('close')">关闭</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAppStore } from '@/stores/app'
import adminAPI from '@/api/admin'
import type { InjectVersion } from '@/api/admin/accounts'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ close: []; updated: [] }>()
const appStore = useAppStore()
const loading = ref(false)
const saving = ref(false)
const versions = ref<InjectVersion[]>([])
const newImage = ref('')
const newLabel = ref('')
const newCLI = ref('')
const newNotes = ref('')

const load = async () => {
  loading.value = true
  try {
    const result = await adminAPI.accounts.getInjectVersions()
    versions.value = result.versions || []
  } catch (e: any) {
    appStore.showError(e.response?.data?.message || '读取版本目录失败')
  } finally { loading.value = false }
}

const addVersion = async () => {
  saving.value = true
  try {
    await adminAPI.accounts.createInjectVersion({
      image: newImage.value.trim(), label: newLabel.value.trim(),
      cli_version: newCLI.value.trim(), notes: newNotes.value.trim()
    })
    newImage.value = ''; newLabel.value = ''; newCLI.value = ''; newNotes.value = ''
    appStore.showSuccess('版本已登记并固定 digest')
    emit('updated')
    await load()
  } catch (e: any) {
    appStore.showError(e.response?.data?.message || '登记版本失败')
  } finally { saving.value = false }
}

const setStatus = async (version: InjectVersion, status: string) => {
  if (!version.id) return
  try {
    await adminAPI.accounts.updateInjectVersion(version.id, { status: status as any })
    await load()
  } catch (e: any) { appStore.showError(e.response?.data?.message || '更新版本状态失败') }
}

const setDefault = async (version: InjectVersion) => {
  if (!version.id) return
  try {
    await adminAPI.accounts.updateInjectVersion(version.id, { is_default: true })
    await load()
  } catch (e: any) { appStore.showError(e.response?.data?.message || '设置默认版本失败') }
}

const refreshDigest = async (version: InjectVersion) => {
  if (!version.id) return
  try {
    await adminAPI.accounts.refreshInjectVersion(version.id)
    appStore.showSuccess('digest 已刷新')
    await load()
  } catch (e: any) { appStore.showError(e.response?.data?.message || '刷新 digest 失败') }
}

const statusClass = (status?: string) => status === 'banned'
  ? 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-300'
  : status === 'deprecated'
    ? 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
    : 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'

watch(() => props.show, (visible) => { if (visible) load() })
</script>
