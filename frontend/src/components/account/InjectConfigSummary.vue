<template>
  <div class="rounded-xl border border-blue-200 bg-blue-50/60 p-4 dark:border-blue-800 dark:bg-blue-950/20">
    <div class="mb-3 flex items-center justify-between gap-3">
      <div>
        <div class="text-sm font-medium text-gray-900 dark:text-white">claude-inject 容器配置</div>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">只读；镜像、代理和授权请在容器管理中修改。</p>
      </div>
      <span class="rounded-full bg-blue-100 px-2 py-0.5 text-[10px] font-medium text-blue-700 dark:bg-blue-900/40 dark:text-blue-300">
        {{ inject.state || 'unknown' }}
      </span>
    </div>
    <div class="grid gap-2 text-xs sm:grid-cols-2">
      <div><span class="text-gray-500">Claude Code：</span><span class="font-mono text-gray-800 dark:text-gray-200">{{ inject.cli_version || '-' }}</span></div>
      <div class="sm:col-span-2"><span class="text-gray-500">镜像：</span><span class="break-all font-mono text-gray-800 dark:text-gray-200">{{ inject.image || '-' }}</span></div>
      <div class="sm:col-span-2" v-if="inject.image_digest"><span class="text-gray-500">Digest：</span><span class="break-all font-mono text-gray-800 dark:text-gray-200">{{ inject.image_digest }}</span></div>
      <div><span class="text-gray-500">授权：</span><span class="text-gray-800 dark:text-gray-200">{{ inject.auth_kind || '-' }} · {{ authLabel }}</span></div>
      <div><span class="text-gray-500">代理：</span><span class="text-gray-800 dark:text-gray-200">{{ inject.proxy_name || '未选择' }} {{ inject.proxy_protocol ? `· ${inject.proxy_protocol}` : '' }}</span></div>
      <div v-if="inject.proxy_host"><span class="text-gray-500">入口：</span><span class="font-mono text-gray-800 dark:text-gray-200">{{ inject.proxy_host }}:{{ inject.proxy_port }}</span></div>
      <div v-if="inject.proxy_exit_ip"><span class="text-gray-500">出口 IP：</span><span class="font-mono text-gray-800 dark:text-gray-200">{{ inject.proxy_exit_ip }} {{ inject.proxy_country ? `(${inject.proxy_country})` : '' }}</span></div>
      <div><span class="text-gray-500">最大会话：</span><span class="text-gray-800 dark:text-gray-200">{{ inject.max_sessions ?? '-' }}</span></div>
      <div><span class="text-gray-500">最大并发：</span><span class="text-gray-800 dark:text-gray-200">{{ inject.max_concurrent ?? '-' }}</span></div>
      <div><span class="text-gray-500">RPM：</span><span class="text-gray-800 dark:text-gray-200">{{ inject.max_rpm ?? '-' }}</span></div>
      <div><span class="text-gray-500">TPM：</span><span class="text-gray-800 dark:text-gray-200">{{ inject.max_tpm ?? '-' }}</span></div>
      <div class="sm:col-span-2" v-if="inject.version_label"><span class="text-gray-500">版本目录：</span><span class="text-gray-800 dark:text-gray-200">{{ inject.version_label }}</span></div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ inject: Record<string, any> }>()
const authLabel = computed(() => {
  if (props.inject.auth_email) return `已授权 · ${props.inject.auth_email}`
  return props.inject.state === 'active' ? '已授权（容器内）' : '未完成'
})
</script>
