<template>
  <div class="rounded-lg border border-blue-200 bg-blue-50 p-4 dark:border-blue-700 dark:bg-blue-900/30">
    <div class="flex items-start gap-4">
      <div class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-lg bg-blue-500">
        <Icon name="link" size="md" class="text-white" />
      </div>
      <div class="flex-1">
        <h4 class="mb-1 font-semibold text-blue-900 dark:text-blue-200">
          {{ authKind === 'setup-token' ? 'Claude Setup Token 授权' : 'Claude 账号授权' }}
        </h4>
        <p class="mb-4 text-sm text-blue-700 dark:text-blue-300">
          授权码兑换、Token 保存和续期均由隔离的 claude-inject 容器完成。Sub2API 不保存任何容器账号的 access / refresh token。
        </p>

        <template v-if="authKind === 'setup-token'">
          <div class="mb-4 rounded-lg border border-blue-200 bg-white/80 p-3 dark:border-blue-700 dark:bg-gray-800/80">
            <div class="mb-1 text-sm font-medium text-gray-800 dark:text-gray-200">1. 粘贴 Setup Token</div>
            <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
              在服务器运行 <code class="rounded bg-gray-100 px-1 py-0.5 dark:bg-gray-700">claude setup-token</code>
              生成长期 Token，然后粘贴到此处。Token 只发送给本账号的容器。
            </p>
            <textarea
              v-model="setupToken"
              rows="3"
              class="input w-full resize-y font-mono text-sm"
              placeholder="粘贴 sk-ant-oat01-… 或 setup-token 输出…"
              autocomplete="off"
            ></textarea>
            <input
              v-model="setupEmail"
              class="input mt-2 w-full text-sm"
              placeholder="账号邮箱（可选；留空则由容器向上游读取）"
              autocomplete="off"
            />
          </div>

          <div v-if="error" class="mb-3 rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-600 dark:border-red-700 dark:bg-red-900/30 dark:text-red-300">
            {{ error }}
          </div>

          <button
            type="button"
            class="btn btn-primary w-full"
            :disabled="loading || !setupToken.trim()"
            @click="$emit('authorize-token', setupToken.trim(), setupEmail.trim())"
          >
            {{ loading ? '正在写入容器并启动…' : '导入 Token 并完成部署' }}
          </button>
        </template>

        <template v-else>
          <div class="mb-4 rounded-lg border border-blue-200 bg-white/80 p-3 dark:border-blue-700 dark:bg-gray-800/80">
            <div class="mb-1 text-sm font-medium text-gray-800 dark:text-gray-200">1. 生成授权 URL</div>
            <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
              授权方式：手动授权（Voice 暂未启用）
            </p>
            <button
              type="button"
              class="btn btn-primary"
              :disabled="loading"
              @click="$emit('generate')"
            >
              {{ loading ? '正在生成…' : '生成授权 URL' }}
            </button>
            <div v-if="authUrl" class="mt-3 break-all rounded-lg bg-blue-50 p-2 font-mono text-xs text-blue-800 dark:bg-blue-950/40 dark:text-blue-200">
              {{ authUrl }}
            </div>
          </div>

          <div class="mb-4 rounded-lg border border-blue-200 bg-white/80 p-3 dark:border-blue-700 dark:bg-gray-800/80">
            <div class="mb-1 text-sm font-medium text-gray-800 dark:text-gray-200">2. 粘贴授权码</div>
            <p class="mb-3 text-xs text-gray-500 dark:text-gray-400">
              在浏览器完成授权后，将页面显示的完整授权码（code#state 或回调 URL）粘贴到这里。
            </p>
            <textarea
              v-model="code"
              rows="3"
              class="input w-full resize-y font-mono text-sm"
              placeholder="粘贴 Claude 页面复制的授权码…"
            ></textarea>
          </div>

          <div v-if="error" class="mb-3 rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-600 dark:border-red-700 dark:bg-red-900/30 dark:text-red-300">
            {{ error }}
          </div>

          <button
            type="button"
            class="btn btn-primary w-full"
            :disabled="loading || !authUrl || !code.trim()"
            @click="$emit('authorize', code.trim())"
          >
            {{ loading ? '正在授权并启动容器…' : '授权并完成部署' }}
          </button>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import Icon from '@/components/icons/Icon.vue'

defineProps<{
  authKind: 'oauth' | 'setup-token'
  authUrl: string
  loading: boolean
  error: string
}>()

defineEmits<{
  (e: 'generate'): void
  (e: 'authorize', code: string): void
  (e: 'authorize-token', token: string, email: string): void
}>()

const code = ref('')
const setupToken = ref('')
const setupEmail = ref('')
</script>
