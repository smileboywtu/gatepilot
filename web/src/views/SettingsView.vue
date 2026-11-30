<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  ExternalLink,
  Globe,
  Lock,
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
import PageHeader from '@/components/ui/PageHeader.vue'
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
  default_worker_concurrency: 5,
  default_timeout_minutes: 0,
  wrapup_grace_seconds: 15,
})

// 流量代理与目标 TLS 兼容配置（专用于目标探测请求）
const requestProxyUrl = ref('')
const noProxy = ref('127.0.0.1,localhost')
const probeInsecureSkipVerify = ref(true)
const probeAllowLegacyTLS = ref(true)
const probeCustomCAPEM = ref('')
const showCustomCAPEM = ref(false)

type ProxyFieldKey = 'request' | 'search'
const testingProxyKey = ref<ProxyFieldKey | null>(null)
const proxyTestResults = ref<Partial<Record<ProxyFieldKey, ProxyTestResult>>>({})

// 网络搜索配置（含独立搜索代理）
const searchEnabled = ref(false)
const searchProvider = ref<WebSearchProvider>('duckduckgo')
const searchApiKey = ref('')
const searchMaskedKey = ref('')
const searchBaseUrl = ref('')
const searchMaxResults = ref(5)
const searchProxyUrl = ref('')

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
    value: 'serpapi',
    label: 'SerpAPI',
    desc: 'Google / 多引擎结构化搜索 API',
    needsKey: true,
    baseUrlPlaceholder: '默认：https://serpapi.com/search.json',
  },
  {
    value: 'deepseek',
    label: 'DeepSeek',
    desc: 'DeepSeek 联网/搜索中转',
    needsKey: true,
    baseUrlPlaceholder: '默认：https://api.deepseek.com/v1',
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
      default_worker_concurrency: data.default_worker_concurrency ?? 5,
      default_timeout_minutes: data.default_timeout_minutes ?? 0,
      wrapup_grace_seconds: data.wrapup_grace_seconds ?? 15,
    }
    requestProxyUrl.value = data.request_proxy_url || ''
    noProxy.value = data.no_proxy ?? '127.0.0.1,localhost'
    probeInsecureSkipVerify.value = data.probe_insecure_skip_verify ?? true
    probeAllowLegacyTLS.value = data.probe_allow_legacy_tls ?? true
    probeCustomCAPEM.value = data.probe_custom_ca_pem || ''
    if (probeCustomCAPEM.value.trim()) {
      showCustomCAPEM.value = true
    }

    searchEnabled.value = Boolean(data.web_search?.enabled)
    const provider = data.web_search?.provider
    searchProvider.value =
      provider === 'serpapi' || provider === 'deepseek' ? provider : 'duckduckgo'
    searchApiKey.value = ''
    searchMaskedKey.value = data.web_search?.masked_key || ''
    searchBaseUrl.value = data.web_search?.base_url || ''
    searchMaxResults.value = data.web_search?.max_results || 5
    searchProxyUrl.value = data.web_search?.search_proxy_url || ''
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
      request_proxy_url: requestProxyUrl.value.trim(),
      no_proxy: noProxy.value.trim() || '127.0.0.1,localhost',
      probe_insecure_skip_verify: probeInsecureSkipVerify.value,
      probe_allow_legacy_tls: probeAllowLegacyTLS.value,
      probe_custom_ca_pem: probeCustomCAPEM.value.trim(),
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
    feedbackMsg.value = '系统设置（流量代理与网络搜索配置）已保存生效'
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存系统设置失败'
  } finally {
    saving.value = false
  }
}

async function handleTestProxy(key: ProxyFieldKey) {
  const url = key === 'request' ? requestProxyUrl.value.trim() : searchProxyUrl.value.trim()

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
    <!-- 统一页头 -->
    <PageHeader
      title="系统设置"
      subtitle="独立管理目标探测流量代理与 Worker 自主网络搜索能力；LLM 代理请在「LLM 配置」中按模型单独设置"
    >
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadSettings">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" :disabled="saving" @click="handleSaveSettings">
          <Save class="h-4 w-4" />
          <span>{{ saving ? '保存中...' : '保存全部设置' }}</span>
        </Button>
      </template>
    </PageHeader>

    <div
      v-if="errorMsg"
      class="rounded-xl border border-red-300 bg-red-50 px-4 py-3 text-xs text-red-700"
    >
      {{ errorMsg }}
    </div>
    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-300 bg-emerald-50 px-4 py-3 text-xs text-emerald-800"
    >
      {{ feedbackMsg }}
    </div>

    <div class="grid grid-cols-1 gap-6 lg:grid-cols-12">
      <!-- 卡片 1：流量代理（目标探测请求） -->
      <Card class="space-y-5 lg:col-span-6">
        <div class="flex items-center justify-between gap-2 border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <Globe class="h-4 w-4 text-neutral-700" />
            <div>
              <h2 class="text-sm font-semibold text-neutral-950">流量代理（目标探测请求）</h2>
              <p class="text-[11px] text-neutral-500">仅作用于 Worker 发起的目标探测与复测 HTTP 请求，与 LLM / 搜索代理完全隔离</p>
            </div>
          </div>
          <Badge variant="slate" class="font-mono-code text-[10px]">目标流量</Badge>
        </div>

        <!-- 流量代理地址 -->
        <div class="space-y-1.5">
          <label class="flex items-center justify-between text-xs font-medium text-neutral-700">
            <span>探测代理地址（Request Proxy）</span>
            <span class="text-[11px] font-normal text-neutral-500">留空直连，支持 http://、https://、socks5://</span>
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
            :class="proxyTestResults.request.ok ? 'text-emerald-700' : 'text-red-700'"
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

        <!-- NO_PROXY 白名单 -->
        <div class="space-y-1.5 border-t border-neutral-200 pt-4">
          <label class="flex items-center justify-between text-xs font-medium text-neutral-700">
            <span class="flex items-center gap-1.5">
              <Shield class="h-3.5 w-3.5 text-neutral-700" />
              <span>NO_PROXY 绕过白名单</span>
            </span>
            <span class="text-[11px] font-normal text-neutral-500">逗号分隔，默认 127.0.0.1,localhost</span>
          </label>
          <Input
            v-model="noProxy"
            placeholder="127.0.0.1,localhost,.local"
            class="font-mono-code text-xs"
          />
          <p class="text-[11px] text-neutral-500">
            命中的本地或内网目标（如内置靶场 127.0.0.1）将强制直连，避免经过外部代理导致回环失败。
          </p>
        </div>

        <!-- 目标探测 TLS 兼容配置 -->
        <div class="space-y-3 border-t border-neutral-200 pt-4">
          <div class="flex items-center justify-between text-xs font-medium text-neutral-700">
            <span class="flex items-center gap-1.5">
              <Lock class="h-3.5 w-3.5 text-neutral-700" />
              <span>目标探测 TLS / 证书兼容（仅目标流量）</span>
            </span>
            <span class="text-[11px] font-normal text-neutral-500">不影响 LLM / 搜索 / MCP 严格校验</span>
          </div>

          <div class="space-y-2 rounded-xl border border-neutral-200 bg-neutral-50 p-3">
            <label class="flex cursor-pointer items-start gap-2.5 text-xs text-neutral-700">
              <input
                v-model="probeInsecureSkipVerify"
                type="checkbox"
                class="mt-0.5 h-3.5 w-3.5 shrink-0 cursor-pointer rounded border-neutral-300 bg-white accent-neutral-900"
              />
              <div>
                <div class="font-medium text-neutral-950">忽略目标自签名 / 非官方 SSL 证书</div>
                <div class="text-[11px] text-neutral-500">
                  允许 Worker 与复测专家探测测试环境、内网 IP 或自签 HTTPS 站点
                </div>
              </div>
            </label>

            <label class="flex cursor-pointer items-start gap-2.5 border-t border-neutral-200 pt-2 text-xs text-neutral-700">
              <input
                v-model="probeAllowLegacyTLS"
                type="checkbox"
                class="mt-0.5 h-3.5 w-3.5 shrink-0 cursor-pointer rounded border-neutral-300 bg-white accent-neutral-900"
              />
              <div>
                <div class="font-medium text-neutral-950">兼容低版本 TLS（TLS 1.0 / 1.1 及旧密码套件）</div>
                <div class="text-[11px] text-neutral-500">
                  自动放开 TLS 1.0/1.1 协商及传统密码套件，适配老旧注册入口与历史网关
                </div>
              </div>
            </label>
          </div>

          <!-- 可折叠自定义 CA PEM -->
          <div class="rounded-xl border border-neutral-200 bg-neutral-50">
            <button
              type="button"
              class="flex w-full cursor-pointer items-center justify-between px-3 py-2 text-left text-xs text-neutral-700 hover:text-neutral-950"
              @click="showCustomCAPEM = !showCustomCAPEM"
            >
              <span class="font-medium">
                自定义 CA 根证书 PEM（可选）
                <span v-if="probeCustomCAPEM.trim()" class="ml-1.5 text-[10px] font-semibold text-emerald-700">已配置</span>
              </span>
              <ChevronUp v-if="showCustomCAPEM" class="h-3.5 w-3.5 text-neutral-500" />
              <ChevronDown v-else class="h-3.5 w-3.5 text-neutral-500" />
            </button>
            <div v-if="showCustomCAPEM" class="space-y-1.5 border-t border-neutral-200 p-3">
              <textarea
                v-model="probeCustomCAPEM"
                rows="4"
                placeholder="-----BEGIN CERTIFICATE-----&#10;...&#10;-----END CERTIFICATE-----"
                class="w-full rounded-lg border border-neutral-300 bg-white px-2.5 py-2 font-mono-code text-[11px] text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
              />
              <p class="text-[11px] text-neutral-500">
                关闭「忽略自签名证书」时，可将企业私有 CA 或代理（如 Burp / mitmproxy）根证书粘贴至此。
              </p>
            </div>
          </div>
        </div>
      </Card>

      <!-- 卡片 2：网络搜索配置 -->
      <Card class="space-y-5 lg:col-span-6">
        <div class="flex items-center justify-between gap-2 border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <Search class="h-4 w-4 text-neutral-700" />
            <div>
              <h2 class="text-sm font-semibold text-neutral-950">网络搜索配置（Web Search）</h2>
              <p class="text-[11px] text-neutral-500">启用后 Worker 可通过 web_search 工具检索框架文档与防护线索</p>
            </div>
          </div>

          <!-- 启用开关 -->
          <div class="flex items-center gap-2">
            <span class="text-xs font-medium" :class="searchEnabled ? 'text-neutral-950' : 'text-neutral-500'">
              {{ searchEnabled ? '已启用' : '未启用' }}
            </span>
            <button
              type="button"
              role="switch"
              :aria-checked="searchEnabled"
              class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
              :class="
                searchEnabled
                  ? 'border-neutral-950 bg-neutral-950'
                  : 'border-neutral-300 bg-neutral-200'
              "
              @click="searchEnabled = !searchEnabled"
            >
              <span
                class="inline-block h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform"
                :class="searchEnabled ? 'translate-x-4' : 'translate-x-0.5'"
              />
            </button>
          </div>
        </div>

        <!-- 搜索引擎选择 -->
        <div class="space-y-2">
          <label class="block text-xs font-medium text-neutral-700">搜索引擎</label>
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <button
              v-for="item in SEARCH_PROVIDERS"
              :key="item.value"
              type="button"
              class="rounded-xl border px-3 py-2 text-left transition-all cursor-pointer"
              :class="
                searchProvider === item.value
                  ? 'border-neutral-950 bg-neutral-50 text-neutral-950 ring-1 ring-neutral-950'
                  : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400'
              "
              @click="searchProvider = item.value"
            >
              <div class="text-xs font-semibold">{{ item.label }}</div>
              <div class="mt-0.5 truncate text-[10px] text-neutral-500">{{ item.desc }}</div>
            </button>
          </div>
        </div>

        <!-- API Key（脱敏保护） -->
        <div class="space-y-1.5">
          <label class="flex items-center justify-between text-xs font-medium text-neutral-700">
            <span>
              API Key
              <span v-if="!currentProviderMeta.needsKey" class="font-normal text-neutral-500">（当前引擎可选）</span>
            </span>
            <span v-if="searchMaskedKey" class="font-mono-code text-[11px] font-normal text-emerald-700">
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
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">自定义 Base URL（可选）</label>
            <Input
              v-model="searchBaseUrl"
              :placeholder="currentProviderMeta.baseUrlPlaceholder"
              class="font-mono-code text-xs"
            />
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">最大结果数</label>
            <Input
              :model-value="String(searchMaxResults)"
              type="number"
              class="font-mono-code"
              @update:model-value="(v) => (searchMaxResults = Math.min(20, Math.max(1, Number(v) || 5)))"
            />
          </div>
        </div>

        <!-- 搜索代理（专用于网络搜索） -->
        <div class="space-y-1.5 border-t border-neutral-200 pt-4">
          <label class="flex items-center justify-between text-xs font-medium text-neutral-700">
            <span>搜索代理（可选，专用于网络搜索）</span>
            <span class="text-[11px] font-normal text-neutral-500">留空直连，不与流量代理混用</span>
          </label>
          <div class="flex items-center gap-2">
            <Input
              v-model="searchProxyUrl"
              placeholder="例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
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
              <span>{{ testingProxyKey === 'search' ? '测试中...' : '测试代理' }}</span>
            </Button>
          </div>
          <div
            v-if="proxyTestResults.search"
            class="flex items-center gap-1.5 text-[11px]"
            :class="proxyTestResults.search.ok ? 'text-emerald-700' : 'text-red-700'"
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

        <!-- 测试搜索区域 -->
        <div class="space-y-3 rounded-xl border border-neutral-200 bg-neutral-50 p-3.5">
          <div class="flex items-center justify-between">
            <span class="text-xs font-semibold text-neutral-950">实时测试搜索</span>
            <span class="text-[11px] text-neutral-500">请先点击右上角保存设置后再测试最新配置</span>
          </div>
          <div class="flex items-center gap-2">
            <Input
              v-model="testQuery"
              placeholder="输入测试搜索关键词..."
              class="flex-1 text-xs"
              @keyup.enter="handleTestSearch"
            />
            <Button
              variant="primary"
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
              class="flex items-start gap-2 rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-700"
            >
              <XCircle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>{{ searchTestResult.error || searchTestResult.message || '搜索测试失败' }}</span>
            </div>

            <template v-else>
              <div class="flex items-center justify-between text-[11px] text-emerald-700">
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
                  class="rounded-lg border border-neutral-200 bg-white p-2.5 text-xs"
                >
                  <div class="flex items-start justify-between gap-2">
                    <a
                      :href="item.url"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="font-medium text-neutral-950 underline decoration-neutral-400 underline-offset-2 hover:decoration-neutral-950"
                    >
                      {{ item.title || item.url }}
                    </a>
                    <ExternalLink class="mt-0.5 h-3 w-3 shrink-0 text-neutral-400" />
                  </div>
                  <div class="mt-0.5 truncate font-mono-code text-[10px] text-neutral-500">
                    {{ item.url }}
                  </div>
                  <p v-if="item.snippet" class="mt-1 line-clamp-2 text-[11px] leading-relaxed text-neutral-600">
                    {{ item.snippet }}
                  </p>
                </div>
              </div>
              <div v-else class="text-center text-[11px] text-neutral-500">
                搜索成功但结果为空，可尝试更换关键词。
              </div>
            </template>
          </div>
        </div>
      </Card>
    </div>
  </div>
</template>
