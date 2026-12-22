<template>
  <BaseDialog :show="show" :title="`容器账号：${account?.name || ''}`" width="wide" @close="emit('close')">
    <div class="space-y-5">
      <div v-if="loading" class="py-8 text-center text-sm text-gray-500">正在读取容器状态…</div>
      <div v-else-if="error" class="rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-600 dark:border-red-700 dark:bg-red-900/30 dark:text-red-300">
        {{ error }}
        <button class="ml-2 underline" @click="load">重试</button>
      </div>
      <template v-else-if="status">
        <div class="grid gap-3 sm:grid-cols-2">
          <div class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
            <div class="text-xs text-gray-500">部署状态</div>
            <div class="mt-1 flex items-center gap-2">
              <span class="h-2 w-2 rounded-full" :class="status.ready ? 'bg-emerald-500' : 'bg-amber-500'"></span>
              <span class="font-medium text-gray-900 dark:text-white">{{ status.deployment.state }}</span>
              <span class="text-xs text-gray-400">{{ status.ready ? 'worker ready' : '冷启动：首请求预热' }}</span>
            </div>
          </div>
          <div class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
            <div class="text-xs text-gray-500">容器健康</div>
            <div class="mt-1 text-sm text-gray-800 dark:text-gray-200">app: {{ status.app }} / egress: {{ status.egress }}</div>
          </div>
          <div class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
            <div class="text-xs text-gray-500">当前镜像</div>
            <div class="mt-1 break-all font-mono text-xs text-gray-800 dark:text-gray-200">{{ status.deployment.image }}</div>
            <div class="mt-1 text-xs text-gray-500">CLI {{ status.deployment.cli_version }}</div>
          </div>
          <div class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
            <div class="text-xs text-gray-500">授权</div>
            <div class="mt-1 text-sm text-gray-800 dark:text-gray-200">
              {{ status.deployment.auth_kind }} · {{ status.auth_configured ? '已授权' : '未完成' }}
              <span v-if="status.auth_email || (status.auth_configured && account?.name)" class="text-xs text-gray-500">· {{ status.auth_email || account?.name }}</span>
            </div>
            <div class="mt-1 break-all text-xs text-gray-500">{{ status.deployment.base_url }}</div>
            <div v-if="status.deployment.proxy_name" class="mt-1 break-all text-xs text-gray-500">
              代理：{{ status.deployment.proxy_name }} · {{ status.deployment.proxy_protocol }}
              <span v-if="status.deployment.proxy_host"> · {{ status.deployment.proxy_host }}:{{ status.deployment.proxy_port }}</span>
              <span v-if="status.deployment.proxy_exit_ip"> · 出口 {{ status.deployment.proxy_exit_ip }}</span>
              <span v-if="status.deployment.proxy_country"> ({{ status.deployment.proxy_country }})</span>
            </div>
          </div>
        </div>

        <div v-if="status.deployment.last_error" class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/20 dark:text-amber-300">
          {{ status.deployment.last_error }}
        </div>

        <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-600">
          <div class="mb-3 text-sm font-medium text-gray-900 dark:text-white">Egress 代理（SOCKS5）</div>
          <select v-model.number="selectedProxyID" class="input">
            <option :value="null" disabled>请选择 SOCKS5 代理</option>
            <option v-for="proxy in socksProxies" :key="proxy.id" :value="proxy.id">
              {{ proxy.name || '未命名' }} · {{ proxy.protocol }} · {{ proxy.host }}:{{ proxy.port }}
            </option>
          </select>
          <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">
            修改代理会重写 egress secret、重建 egress 并重启 app，预计中断 10–30 秒。
          </p>
          <button class="btn btn-primary mt-3" :disabled="savingProxy || !proxyChanged" @click="saveProxy">
            {{ savingProxy ? '正在切换…' : '保存代理' }}
          </button>
        </div>

        <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-600">
          <div class="mb-3 text-sm font-medium text-gray-900 dark:text-white">升级与容量</div>
          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <div class="flex items-center justify-between gap-2">
                <label class="input-label">Claude Code 版本</label>
                <button type="button" class="text-xs text-primary-600 hover:underline" @click="showVersions = true">版本管理</button>
              </div>
              <select v-model="selectedVersionID" class="input mt-1">
                <option v-for="version in versions" :key="version.id || version.tag" :value="version.id || version.tag">
                  {{ version.label || version.cli_version || version.tag }}{{ version.tag ? ` · ${version.tag}` : '' }}
                </option>
              </select>
            </div>
            <div>
              <label class="input-label">Sub2API 账号并发</label>
              <input v-model.number="concurrency" type="number" min="1" class="input mt-1" />
            </div>
          </div>
          <div class="mt-3 flex flex-wrap gap-2">
            <button class="btn btn-primary" :disabled="saving" @click="save">保存并升级</button>
            <button class="btn btn-secondary" :disabled="saving" @click="restart">重启 app 容器</button>
          </div>
        </div>

        <div class="rounded-xl border border-blue-200 bg-blue-50/60 p-4 dark:border-blue-800 dark:bg-blue-950/20">
          <div class="mb-3 text-sm font-medium text-gray-900 dark:text-white">重新授权</div>
          <template v-if="authKind === 'setup-token'">
            <textarea v-model="setupToken" rows="2" class="input w-full font-mono text-xs" placeholder="粘贴新的 Setup Token" autocomplete="off"></textarea>
            <input v-model="setupEmail" class="input mt-2 w-full text-sm" placeholder="账号邮箱（可选）" autocomplete="off" />
            <button class="btn btn-primary mt-3" :disabled="authLoading || !setupToken.trim()" @click="submitSetupToken">
              {{ authLoading ? '正在导入…' : '导入并重启容器' }}
            </button>
          </template>
          <template v-else>
            <button class="btn btn-primary" :disabled="authLoading" @click="startOAuth">
              {{ authLoading ? '正在生成…' : '生成新的授权 URL' }}
            </button>
            <div v-if="authUrl" class="mt-3 break-all rounded-lg bg-white/80 p-2 font-mono text-xs text-blue-800 dark:bg-gray-900/40 dark:text-blue-200">{{ authUrl }}</div>
            <textarea v-if="authUrl" v-model="authCode" rows="2" class="input mt-2 w-full font-mono text-xs" placeholder="粘贴完整授权码 code#state 或回调 URL"></textarea>
            <button v-if="authUrl" class="btn btn-primary mt-3" :disabled="authLoading || !authCode.trim()" @click="submitOAuth">
              {{ authLoading ? '正在授权…' : '提交授权并重启容器' }}
            </button>
          </template>
          <div v-if="authError" class="mt-2 text-xs text-red-600 dark:text-red-400">{{ authError }}</div>
        </div>

        <div class="text-xs text-gray-500 dark:text-gray-400">
          OAuth / Setup Token 由容器保存和续期；Sub2API 只保存部署元数据和内部管理凭据。
        </div>
      </template>
    </div>
    <template #footer>
      <button class="btn btn-secondary" @click="emit('close')">关闭</button>
    </template>
  </BaseDialog>
  <InjectVersionsModal :show="showVersions" @close="showVersions = false" @updated="load" />
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import InjectVersionsModal from '@/components/account/InjectVersionsModal.vue'
import { useAppStore } from '@/stores/app'
import adminAPI from '@/api/admin'
import type { Account, Proxy } from '@/types'

const props = defineProps<{ show: boolean; account: Account | null; proxies: Proxy[] }>()
const emit = defineEmits<{ close: []; updated: [] }>()
const appStore = useAppStore()
const loading = ref(false)
const saving = ref(false)
const savingProxy = ref(false)
const error = ref('')
const status = ref<any>(null)
const versions = ref<Array<{ id?: string; label?: string; tag: string; cli_version: string; status?: string; is_default?: boolean }>>([])
const selectedImage = ref('')
const selectedVersionID = ref('')
const selectedProxyID = ref<number | null>(null)
const concurrency = ref(10)
const authKind = ref<'oauth' | 'setup-token'>('oauth')
const authUrl = ref('')
const authCode = ref('')
const authSession = ref('')
const setupToken = ref('')
const setupEmail = ref('')
const authLoading = ref(false)
const authError = ref('')
const showVersions = ref(false)

const socksProxies = computed(() =>
  props.proxies.filter((proxy) => {
    if (proxy.protocol !== 'socks5' && proxy.protocol !== 'socks5h') return false
    if (proxy.status !== 'active') return false
    if (proxy.expires_at && new Date(proxy.expires_at).getTime() <= Date.now()) return false
    return true
  })
)
const proxyChanged = computed(() => {
  const current = status.value?.deployment?.proxy_id ?? null
  return selectedProxyID.value != null && selectedProxyID.value !== current
})

const load = async () => {
  if (!props.account) return
  loading.value = true
  error.value = ''
  try {
    const [statusResult, versionsResult] = await Promise.all([
      adminAPI.accounts.getInjectStatus(props.account.id),
      adminAPI.accounts.getInjectVersions()
    ])
    status.value = statusResult
    versions.value = (versionsResult.versions || []).filter((item) => !item.status || item.status === 'active')
    const currentVersion = versions.value.find((item) => item.id === statusResult.deployment?.version_id) ||
      versions.value.find((item) => item.tag === statusResult.deployment?.image) || versions.value[0]
    selectedVersionID.value = currentVersion?.id || currentVersion?.tag || ''
    selectedImage.value = currentVersion?.tag || statusResult.deployment?.image || ''
    selectedProxyID.value = statusResult.deployment?.proxy_id ?? null
    concurrency.value = props.account.concurrency || 10
    authKind.value = statusResult.deployment?.auth_kind === 'setup-token' ? 'setup-token' : 'oauth'
    authUrl.value = ''
    authCode.value = ''
    authError.value = ''
  } catch (e: any) {
    error.value = e.response?.data?.message || e.response?.data?.detail || '读取容器状态失败'
  } finally {
    loading.value = false
  }
}

const saveProxy = async () => {
  if (!props.account || !selectedProxyID.value || !proxyChanged.value) return
  if (!window.confirm('修改 Egress 代理会重建 egress 并重启 app，期间请求会中断约 10–30 秒。确认继续？')) {
    return
  }
  savingProxy.value = true
  try {
    await adminAPI.accounts.updateInjectEgress(props.account.id, selectedProxyID.value)
    appStore.showSuccess('Egress 代理已切换')
    emit('updated')
    await load()
  } catch (e: any) {
    appStore.showError(e.response?.data?.message || e.response?.data?.detail || '切换代理失败')
  } finally {
    savingProxy.value = false
  }
}

const save = async () => {
  if (!props.account) return
  saving.value = true
  try {
    const selected = versions.value.find((item) => (item.id || item.tag) === selectedVersionID.value)
    await adminAPI.accounts.updateInject(props.account.id, {
      version_id: selectedVersionID.value,
      image: selected?.tag || selectedImage.value,
      concurrency: concurrency.value
    })
    appStore.showSuccess('容器配置已更新')
    emit('updated')
    await load()
  } catch (e: any) {
    appStore.showError(e.response?.data?.message || e.response?.data?.detail || '更新失败')
  } finally {
    saving.value = false
  }
}

const restart = async () => {
  if (!props.account) return
  saving.value = true
  try {
    await adminAPI.accounts.restartInject(props.account.id)
    appStore.showSuccess('app 容器已重启')
    await load()
  } catch (e: any) {
    appStore.showError(e.response?.data?.message || e.response?.data?.detail || '重启失败')
  } finally {
    saving.value = false
  }
}

const startOAuth = async () => {
  if (!props.account) return
  authLoading.value = true
  authError.value = ''
  try {
    const result = await adminAPI.accounts.injectAuthUrl(props.account.id, 'manual')
    authUrl.value = result.auth_url
    authSession.value = result.session_id || ''
  } catch (e: any) {
    authError.value = e.response?.data?.message || e.response?.data?.detail || '生成授权 URL 失败'
  } finally {
    authLoading.value = false
  }
}

const submitOAuth = async () => {
  if (!props.account || !authCode.value.trim()) return
  authLoading.value = true
  authError.value = ''
  try {
    await adminAPI.accounts.authorizeInject(props.account.id, authCode.value.trim(), authSession.value)
    appStore.showSuccess('账号已重新授权')
    emit('updated')
    await load()
  } catch (e: any) {
    authError.value = e.response?.data?.message || e.response?.data?.detail || '授权失败'
  } finally {
    authLoading.value = false
  }
}

const submitSetupToken = async () => {
  if (!props.account || !setupToken.value.trim()) return
  authLoading.value = true
  authError.value = ''
  try {
    await adminAPI.accounts.authorizeInjectSetupToken(props.account.id, setupToken.value.trim(), setupEmail.value.trim())
    setupToken.value = ''
    appStore.showSuccess('Setup Token 已更新')
    emit('updated')
    await load()
  } catch (e: any) {
    authError.value = e.response?.data?.message || e.response?.data?.detail || 'Setup Token 导入失败'
  } finally {
    authLoading.value = false
  }
}

watch(() => props.show, (visible) => { if (visible) load() })
</script>
