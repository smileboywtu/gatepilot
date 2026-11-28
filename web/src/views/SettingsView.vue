<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  CheckCircle2,
  ExternalLink,
  Globe,
  Play,
  RefreshCw,
  Save,
  Search,
  Shield,
  XCircle,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import {
  getSystemSettings,
  testProxy,
  testWebSearch,
  updateSystemSettings,
} from '@/api/client'
import type {
  ProxyTestResult,
  SearchTestResult,
  SystemSettings,
  WebSearchProvider,
} from '@/api/types'

const loading = ref(false)
const saving = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

// 基础运行参数保留回传，避免 PUT 覆盖为空
const baseRuntimeSettings = ref({
  default_worker_concurrency: 3,
  default_timeout_minutes: 30,
  wrapup_grace_seconds: 15,
})

// 代理配置
const globalProxyUrl = ref('')
const requestProxyUrl = ref('')
const searchProxyUrl = ref('')
const noProxy = ref('127.0.0.1,localhost')

type ProxyFieldKey = 'global' | 'request' | 'search'
const testingProxyKey = ref<ProxyFieldKey | null>(null)
const proxyTestResults = ref<Partial<Record<ProxyFieldKey, ProxyTestResult>>>({})

// 网络搜索配置
const searchEnabled = ref(false)
const searchProvider = ref<WebSearchProvider>('duckduckgo')
const searchApiKey = ref('')
const searchMaskedKey = ref('')
const searchBaseUrl = ref('')
const searchMaxResults = ref(5)

// 测试搜索状态
const testQuery = ref('OWASP registration rate limit bypass')
const testingSearch = ref(false)
const searchTestResult = ref<SearchTestResult | null>(null)

const SEARCH_PROVIDERS: Array<{
  value: WebSearchProvider
  label: string
  desc: string
  needsKey: boolean
  baseUrlPlaceholder: string
}> = [
  {
    value: 'duckduckgo',
    label: 'DuckDuckGo 免费',
    desc: '免 API Key 开箱即用',
    needsKey: false,
    baseUrlPlaceholder: '可选：留空使用官方默认地址',
  },
  {
    value: 'tavily',
    label: 'Tavily',
    desc: '专为 AI Agent 优化的搜索 API',
    needsKey: true,
    baseUrlPlaceholder: '默认：https://api.tavily.com/search',
  },
  {
    value: 'serper',
    label: 'Serper',
    desc: 'Google 搜索结果 API',
    needsKey: true,
    baseUrlPlaceholder: '默认：https://google.serper.dev/search',
  },
  {
    value: 'brave',
    label: 'Brave',
    desc: 'Brave Search API',
    needsKey: true,
    baseUrlPlaceholder: '默认：https://api.search.brave.com/res/v1/web/search',
  },
  {
    value: 'searxng',
    label: 'SearXNG',
    desc: '自建开源聚合搜索实例',
    needsKey: false,
    baseUrlPlaceholder: '必填：如 http://127.0.0.1:8888',
  },
]

const currentProviderMeta = computed(
  () => SEARCH_PROVIDERS.find((p) => p.value === searchProvider.value) ?? SEARCH_PROVIDERS[0],
)

async function loadSettings() {
  loading.value = true
  errorMsg.value = ''
  try {
    const data = await getSystemSettings()
    baseRuntimeSettings.value = {
      default_worker_concurrency: data.default_worker_concurrency ?? 3,
      default_timeout_minutes: data.default_timeout_minutes ?? 30,
      wrapup_grace_seconds: data.wrapup_grace_seconds ?? 15,
    }
    globalProxyUrl.value = data.global_proxy_url || ''
    requestProxyUrl.value = data.request_proxy_url || ''
    searchProxyUrl.value = data.search_proxy_url || data.web_search?.search_proxy_url || ''
    noProxy.value = data.no_proxy ?? '127.0.0.1,localhost'

    searchEnabled.value = Boolean(data.web_search?.enabled)
    searchProvider.value = data.web_search?.provider || 'duckduckgo'
    searchApiKey.value = ''
    searchMaskedKey.value = data.web_search?.masked_key || ''
    searchBaseUrl.value = data.web_search?.base_url || ''
    searchMaxResults.value = data.web_search?.max_results || 5
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载系统设置失败'
  } finally {
    loading.value = false
  }
}

async function handleSaveSettings() {
  saving.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const payload: SystemSettings = {
      ...baseRuntimeSettings.value,
      global_proxy_url: globalProxyUrl.value.trim(),
      request_proxy_url: requestProxyUrl.value.trim(),
      search_proxy_url: searchProxyUrl.value.trim(),
      no_proxy: noProxy.value.trim() || '127.0.0.1,localhost',
      web_search: {
        enabled: searchEnabled.value,
        provider: searchProvider.value,
        ...(searchApiKey.value.trim() ? { api_key: searchApiKey.value.trim() } : {}),
        base_url: searchBaseUrl.value.trim(),
        max_results: Math.min(20, Math.max(1, Number(searchMaxResults.value) || 5)),
        search_proxy_url: searchProxyUrl.value.trim(),
      },
    }
    const saved = await updateSystemSettings(payload)
    searchApiKey.value = ''
    if (saved.web_search?.masked_key !== undefined) {
      searchMaskedKey.value = saved.web_search.masked_key
    }
    feedbackMsg.value = '系统设置（代理与网络搜索配置）已保存生效'
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存系统设置失败'
  } finally {
    saving.value = false
  }
}

async function handleTestProxy(key: ProxyFieldKey) {
  const url =
    key === 'global'
      ? globalProxyUrl.value.trim()
      : key === 'request'
        ? requestProxyUrl.value.trim()
        : (searchProxyUrl.value.trim() || globalProxyUrl.value.trim())

  if (!url) {
    proxyTestResults.value = {
      ...proxyTestResults.value,
      [key]: { ok: false, message: '请先填写代理地址（如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080）' },
    }
    return
  }

  testingProxyKey.value = key
  try {
    const res = await testProxy(url)
    proxyTestResults.value = { ...proxyTestResults.value, [key]: res }
  } catch (err) {
    proxyTestResults.value = {
      ...proxyTestResults.value,
      [key]: {
        ok: false,
        message: err instanceof Error ? err.message : '代理连通性测试失败',
      },
    }
  } finally {
    testingProxyKey.value = null
  }
}

async function handleTestSearch() {
  const q = testQuery.value.trim()
  if (!q) return
  testingSearch.value = true
  searchTestResult.value = null
  try {
    searchTestResult.value = await testWebSearch(q)
  } catch (err) {
    searchTestResult.value = {
      ok: false,
      error: err instanceof Error ? err.message : '测试搜索调用失败',
    }
  } finally {
    testingSearch.value = false
  }
}

onMounted(() => {
  loadSettings()
})
</script>

<template>
  <div class="space-y-6">
    <!-- 顶部标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">系统设置</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          集中管理出站代理分流（全局 / 目标探测 / 网络搜索）与 Worker 自主网络搜索能力
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" :disabled="loading" @click="loadSettings">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" :disabled="saving" @click="handleSaveSettings">
          <Save class="h-4 w-4" />
          <span>{{ saving ? '保存中...' : '保存全部设置' }}</span>
        </Button>
      </div>
    </div>

    <div
      v-if="errorMsg"
      class="rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs text-red-300"
    >
      {{ errorMsg }}
    </div>
    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-3 text-xs text-emerald-300"
    >
      {{ feedbackMsg }}
    </div>

    <div class="grid grid-cols-1 gap-6 lg:grid-cols-12">
      <!-- 卡片 1：代理配置 -->
      <Card class="space-y-5 lg:col-span-6">
        <div class="flex items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Globe class="h-4 w-4 text-cyan-400" />
            <div>
              <h2 class="text-sm font-semibold text-slate-100">代理配置（Proxy）</h2>
              <p class="text-[11px] text-slate-400">支持 http://、https://、socks5://，按流量用途独立分流</p>
            </div>
          </div>
          <Badge variant="slate" class="font-mono-code text-[10px]">多路代理</Badge>
        </div>

        <!-- 全局默认代理 -->
        <div class="space-y-1.5">
          <label class="flex items-center justify-between text-xs font-medium text-slate-200">
            <span>全局默认代理（Global Proxy）</span>
            <span class="text-[11px] font-normal text-slate-400">用于 LLM API 与 MCP 远端连接</span>
          </label>
          <div class="flex items-center gap-2">
            <Input
              v-model="globalProxyUrl"
              placeholder="例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
              class="flex-1 font-mono-code text-xs"
            />
            <Button
              variant="outline"
              size="sm"
              class="shrink-0"
              :disabled="testingProxyKey === 'global'"
              @click="handleTestProxy('global')"
            >
              <Play class="h-3 w-3" />
              <span>{{ testingProxyKey === 'global' ? '测试中...' : '测试连通' }}</span>
            </Button>
          </div>
          <div
            v-if="proxyTestResults.global"
            class="flex items-center gap-1.5 text-[11px]"
            :class="proxyTestResults.global.ok ? 'text-emerald-400' : 'text-red-400'"
          >
            <CheckCircle2 v-if="proxyTestResults.global.ok" class="h-3.5 w-3.5 shrink-0" />
            <XCircle v-else class="h-3.5 w-3.5 shrink-0" />
            <span>
              {{
                proxyTestResults.global.message ||
                proxyTestResults.global.error ||
                (proxyTestResults.global.ok ? '代理连通正常' : '代理连接失败')
              }}
              <template v-if="proxyTestResults.global.latency_ms">
                ({{ proxyTestResults.global.latency_ms }}ms)
              </template>
            </span>
          </div>
        </div>

        <!-- 网络请求代理 -->
        <div class="space-y-1.5 border-t border-[#1E293B] pt-4">
          <label class="flex items-center justify-between text-xs font-medium text-slate-200">
            <span>网络请求代理（Request Proxy）</span>
            <span class="text-[11px] font-normal text-cyan-400">专用于 Worker 目标探测（留空直连）</span>
          </label>
          <div class="flex items-center gap-2">
            <Input
              v-model="requestProxyUrl"
              placeholder="例如：http://127.0.0.1:8082（可接 Burp / 住宅出口代理）"
              class="flex-1 font-mono-code text-xs"
            />
            <Button
              variant="outline"
              size="sm"
              class="shrink-0"
              :disabled="testingProxyKey === 'request'"
              @click="handleTestProxy('request')"
            >
              <Play class="h-3 w-3" />
              <span>{{ testingProxyKey === 'request' ? '测试中...' : '测试连通' }}</span>
            </Button>
          </div>
          <div
            v-if="proxyTestResults.request"
            class="flex items-center gap-1.5 text-[11px]"
            :class="proxyTestResults.request.ok ? 'text-emerald-400' : 'text-red-400'"
          >
            <CheckCircle2 v-if="proxyTestResults.request.ok" class="h-3.5 w-3.5 shrink-0" />
            <XCircle v-else class="h-3.5 w-3.5 shrink-0" />
            <span>
              {{
                proxyTestResults.request.message ||
                proxyTestResults.request.error ||
                (proxyTestResults.request.ok ? '代理连通正常' : '代理连接失败')
              }}
              <template v-if="proxyTestResults.request.latency_ms">
                ({{ proxyTestResults.request.latency_ms }}ms)
              </template>
            </span>
          </div>
        </div>

        <!-- 网络搜索代理 -->
        <div class="space-y-1.5 border-t border-[#1E293B] pt-4">
          <label class="flex items-center justify-between text-xs font-medium text-slate-200">
            <span>网络搜索代理（Search Proxy）</span>
            <span class="text-[11px] font-normal text-slate-400">专用于 web_search，留空回退全局代理</span>
          </label>
          <div class="flex items-center gap-2">
            <Input
              v-model="searchProxyUrl"
              placeholder="留空则自动回退至上方全局默认代理"
              class="flex-1 font-mono-code text-xs"
            />
            <Button
              variant="outline"
              size="sm"
              class="shrink-0"
              :disabled="testingProxyKey === 'search'"
              @click="handleTestProxy('search')"
            >
              <Play class="h-3 w-3" />
              <span>{{ testingProxyKey === 'search' ? '测试中...' : '测试连通' }}</span>
            </Button>
          </div>
          <div
            v-if="proxyTestResults.search"
            class="flex items-center gap-1.5 text-[11px]"
            :class="proxyTestResults.search.ok ? 'text-emerald-400' : 'text-red-400'"
          >
            <CheckCircle2 v-if="proxyTestResults.search.ok" class="h-3.5 w-3.5 shrink-0" />
            <XCircle v-else class="h-3.5 w-3.5 shrink-0" />
            <span>
              {{
                proxyTestResults.search.message ||
                proxyTestResults.search.error ||
                (proxyTestResults.search.ok ? '代理连通正常' : '代理连接失败')
              }}
              <template v-if="proxyTestResults.search.latency_ms">
                ({{ proxyTestResults.search.latency_ms }}ms)
              </template>
            </span>
          </div>
        </div>

        <!-- NO_PROXY 白名单 -->
        <div class="space-y-1.5 border-t border-[#1E293B] pt-4">
          <label class="flex items-center justify-between text-xs font-medium text-slate-200">
            <span class="flex items-center gap-1.5">
              <Shield class="h-3.5 w-3.5 text-emerald-400" />
              <span>NO_PROXY 绕过白名单</span>
            </span>
            <span class="text-[11px] font-normal text-slate-400">逗号分隔，默认 127.0.0.1,localhost</span>
          </label>
          <Input
            v-model="noProxy"
            placeholder="127.0.0.1,localhost,.local"
            class="font-mono-code text-xs"
          />
          <p class="text-[11px] text-slate-500">
            命中的本地或内网目标（如内置靶场 127.0.0.1）将强制直连，避免经过外部代理导致回环失败。
          </p>
        </div>
      </Card>

      <!-- 卡片 2：网络搜索配置 -->
      <Card class="space-y-5 lg:col-span-6">
        <div class="flex items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Search class="h-4 w-4 text-emerald-400" />
            <div>
              <h2 class="text-sm font-semibold text-slate-100">网络搜索配置（Web Search）</h2>
              <p class="text-[11px] text-slate-400">启用后 Worker 可通过 web_search 工具检索框架文档与防护线索</p>
            </div>
          </div>

          <!-- 启用开关 -->
          <div class="flex items-center gap-2">
            <span class="text-xs" :class="searchEnabled ? 'text-emerald-300' : 'text-slate-500'">
              {{ searchEnabled ? '已启用' : '未启用' }}
            </span>
            <button
              type="button"
              role="switch"
              :aria-checked="searchEnabled"
              class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
              :class="
                searchEnabled
                  ? 'border-emerald-500/60 bg-emerald-500/30'
                  : 'border-[#334155] bg-[#020617]'
              "
              @click="searchEnabled = !searchEnabled"
            >
              <span
                class="inline-block h-3.5 w-3.5 rounded-full transition-transform"
                :class="searchEnabled ? 'translate-x-4 bg-emerald-300' : 'translate-x-0.5 bg-slate-500'"
              />
            </button>
          </div>
        </div>

        <!-- 搜索引擎选择 -->
        <div class="space-y-2">
          <label class="block text-xs font-medium text-slate-200">搜索引擎</label>
          <div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
            <button
              v-for="item in SEARCH_PROVIDERS"
              :key="item.value"
              type="button"
              class="rounded-xl border px-3 py-2 text-left transition-all cursor-pointer"
              :class="
                searchProvider === item.value
                  ? 'border-cyan-500/60 bg-cyan-500/12 text-slate-100'
                  : 'border-[#1E293B] bg-[#020617]/60 text-slate-400 hover:border-slate-600'
              "
              @click="searchProvider = item.value"
            >
              <div class="text-xs font-semibold">{{ item.label }}</div>
              <div class="mt-0.5 truncate text-[10px] opacity-80">{{ item.desc }}</div>
            </button>
          </div>
        </div>

        <!-- API Key（脱敏保护） -->
        <div class="space-y-1.5">
          <label class="flex items-center justify-between text-xs font-medium text-slate-200">
            <span>
              API Key
              <span v-if="!currentProviderMeta.needsKey" class="font-normal text-slate-500">（当前引擎可选）</span>
            </span>
            <span v-if="searchMaskedKey" class="font-mono-code text-[11px] font-normal text-emerald-400">
              当前已保存：{{ searchMaskedKey }}
            </span>
          </label>
          <Input
            v-model="searchApiKey"
            type="password"
            :placeholder="searchMaskedKey ? '留空保留原值，输入新密钥则覆盖更新' : '请输入搜索引擎 API Key'"
          />
        </div>

        <!-- 自定义 Base URL & 最大结果数 -->
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">自定义 Base URL（可选）</label>
            <Input
              v-model="searchBaseUrl"
              :placeholder="currentProviderMeta.baseUrlPlaceholder"
              class="font-mono-code text-xs"
            />
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">最大结果数</label>
            <Input
              :model-value="String(searchMaxResults)"
              type="number"
              class="font-mono-code"
              @update:model-value="(v) => (searchMaxResults = Math.min(20, Math.max(1, Number(v) || 5)))"
            />
          </div>
        </div>

        <!-- 测试搜索区域 -->
        <div class="space-y-3 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
          <div class="flex items-center justify-between">
            <span class="text-xs font-semibold text-slate-200">实时测试搜索</span>
            <span class="text-[11px] text-slate-500">请先点击右上角保存设置后再测试最新配置</span>
          </div>
          <div class="flex items-center gap-2">
            <Input
              v-model="testQuery"
              placeholder="输入测试搜索关键词..."
              class="flex-1 text-xs"
              @keyup.enter="handleTestSearch"
            />
            <Button
              variant="cyan"
              size="sm"
              class="shrink-0"
              :disabled="testingSearch || !testQuery.trim()"
              @click="handleTestSearch"
            >
              <Search class="h-3.5 w-3.5" />
              <span>{{ testingSearch ? '搜索中...' : '测试搜索' }}</span>
            </Button>
          </div>

          <div v-if="searchTestResult" class="space-y-2 pt-1">
            <div
              v-if="!searchTestResult.ok"
              class="flex items-start gap-2 rounded-lg border border-red-500/35 bg-red-500/10 px-3 py-2 text-xs text-red-300"
            >
              <XCircle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>{{ searchTestResult.error || searchTestResult.message || '搜索测试失败' }}</span>
            </div>

            <template v-else>
              <div class="flex items-center justify-between text-[11px] text-emerald-400">
                <span class="flex items-center gap-1.5">
                  <CheckCircle2 class="h-3.5 w-3.5" />
                  <span>搜索成功，返回 {{ searchTestResult.results?.length ?? 0 }} 条结果</span>
                </span>
                <span v-if="searchTestResult.latency_ms" class="font-mono-code opacity-80">
                  {{ searchTestResult.latency_ms }}ms
                </span>
              </div>

              <div v-if="searchTestResult.results?.length" class="max-h-56 space-y-2 overflow-y-auto pr-1">
                <div
                  v-for="(item, idx) in searchTestResult.results"
                  :key="`${item.url}-${idx}`"
                  class="rounded-lg border border-[#1E293B] bg-[#0F172A]/80 p-2.5 text-xs"
                >
                  <div class="flex items-start justify-between gap-2">
                    <a
                      :href="item.url"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="font-medium text-cyan-300 hover:underline"
                    >
                      {{ item.title || item.url }}
                    </a>
                    <ExternalLink class="mt-0.5 h-3 w-3 shrink-0 text-slate-500" />
                  </div>
                  <div class="mt-0.5 truncate font-mono-code text-[10px] text-slate-500">
                    {{ item.url }}
                  </div>
                  <p v-if="item.snippet" class="mt-1 line-clamp-2 text-[11px] leading-relaxed text-slate-300">
                    {{ item.snippet }}
                  </p>
                </div>
              </div>
              <div v-else class="text-center text-[11px] text-slate-500">
                搜索成功但结果为空，可尝试更换关键词。
              </div>
            </template>
          </div>
        </div>
      </Card>
    </div>
  </div>
</template>
