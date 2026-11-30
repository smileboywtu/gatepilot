<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ChevronLeft, ChevronRight, Radio, RefreshCw, Search, Shield, Tag } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Table from '@/components/ui/Table.vue'
import TrafficReplayDrawer from '@/components/TrafficReplayDrawer.vue'
import { listTraffic } from '@/api/client'
import { formatTime } from '@/lib/utils'
import type { TrafficRecord } from '@/api/types'

const loading = ref(false)
const records = ref<TrafficRecord[]>([])
const keyword = ref('')
const methodFilter = ref('all')
const statusFilter = ref('all')
const selectedRecord = ref<TrafficRecord | null>(null)
const drawerOpen = ref(false)
const currentPage = ref(1)
const pageSize = ref(25)

async function loadTraffic() {
  loading.value = true
  try {
    records.value = await listTraffic()
  } finally {
    loading.value = false
  }
}

const filteredRecords = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return records.value.filter((rec) => {
    if (methodFilter.value !== 'all' && rec.method.toUpperCase() !== methodFilter.value) return false
    if (statusFilter.value === '2xx' && (rec.status_code < 200 || rec.status_code >= 300)) return false
    if (statusFilter.value === '429_403' && rec.status_code !== 429 && rec.status_code !== 403) return false
    if (statusFilter.value === '4xx_5xx' && rec.status_code < 400) return false
    if (!kw) return true
    return (
      rec.url.toLowerCase().includes(kw) ||
      (rec.task_id || '').toLowerCase().includes(kw) ||
      (rec.request_body || '').toLowerCase().includes(kw) ||
      (rec.response_body || '').toLowerCase().includes(kw)
    )
  })
})

const totalPages = computed(() => Math.max(1, Math.ceil(filteredRecords.value.length / pageSize.value)))

const paginatedRecords = computed(() => {
  const page = Math.min(currentPage.value, totalPages.value)
  const start = (page - 1) * pageSize.value
  return filteredRecords.value.slice(start, start + pageSize.value)
})

watch([keyword, methodFilter, statusFilter, pageSize], () => {
  currentPage.value = 1
})

function openReplay(rec: TrafficRecord) {
  selectedRecord.value = rec
  drawerOpen.value = true
}

onMounted(() => {
  loadTraffic()
})
</script>

<template>
  <div class="space-y-5">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">全局流量录制</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          检索所有经由安全护栏发出的染色探测请求与脱敏响应，支持单条展开详情与 cURL 回放
        </p>
      </div>
      <Button variant="outline" size="sm" :disabled="loading" @click="loadTraffic">
        <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
        <span>刷新流量</span>
      </Button>
    </div>

    <!-- 检索与过滤栏 -->
    <Card :padded="false" class="p-3.5">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-2">
          <div class="inline-flex rounded-lg border border-[#1E293B] bg-[#020617] p-1 text-xs">
            <button
              v-for="m in ['all', 'GET', 'POST', 'PUT']"
              :key="m"
              type="button"
              class="rounded-md px-2.5 py-1 font-medium cursor-pointer"
              :class="methodFilter === m ? 'bg-[#1E293B] text-cyan-300' : 'text-slate-400 hover:text-slate-200'"
              @click="methodFilter = m"
            >
              {{ m === 'all' ? '全部方法' : m }}
            </button>
          </div>

          <div class="inline-flex rounded-lg border border-[#1E293B] bg-[#020617] p-1 text-xs">
            <button
              v-for="s in [
                { id: 'all', label: '全部状态' },
                { id: '2xx', label: '2xx 放行' },
                { id: '429_403', label: '429/403 拦截' },
                { id: '4xx_5xx', label: '4xx/5xx 异常' },
              ]"
              :key="s.id"
              type="button"
              class="rounded-md px-2.5 py-1 font-medium cursor-pointer"
              :class="statusFilter === s.id ? 'bg-[#1E293B] text-cyan-300' : 'text-slate-400 hover:text-slate-200'"
              @click="statusFilter = s.id"
            >
              {{ s.label }}
            </button>
          </div>
        </div>

        <div class="relative w-full sm:w-80">
          <Search class="pointer-events-none absolute top-2.5 left-3 h-4 w-4 text-slate-500" />
          <Input v-model="keyword" placeholder="检索 URL、任务 ID 或请求/响应正文..." class="pl-9" />
        </div>
      </div>
    </Card>

    <Card v-if="!filteredRecords.length" class="py-16 text-center">
      <Radio class="mx-auto mb-3 h-10 w-10 text-slate-600" />
      <div class="text-sm font-medium text-slate-300">
        {{ records.length ? '未找到匹配的流量记录' : '暂无染色流量记录' }}
      </div>
      <p class="mt-1 text-xs text-slate-500">
        启动评估任务后，AI Worker 发起的每一次 HTTP 探测都会自动染色、脱敏并归档于此。
      </p>
    </Card>

    <Table v-else>
      <thead class="bg-[#0F172A] text-xs text-slate-400">
        <tr class="border-b border-[#1E293B]">
          <th class="px-4 py-3 font-medium">时间</th>
          <th class="px-4 py-3 font-medium">方法</th>
          <th class="px-4 py-3 font-medium">目标 URL</th>
          <th class="px-4 py-3 font-medium">状态码</th>
          <th class="px-4 py-3 font-medium">耗时</th>
          <th class="px-4 py-3 font-medium">染色与脱敏</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-[#1E293B] bg-[#020617]/70 text-xs">
        <tr
          v-for="rec in paginatedRecords"
          :key="rec.id"
          class="transition-colors hover:bg-[#0F172A]/80 cursor-pointer"
          @click="openReplay(rec)"
        >
          <td class="px-4 py-3 font-mono-code text-[11px] text-slate-400">{{ formatTime(rec.created_at) }}</td>
          <td class="px-4 py-3">
            <Badge variant="cyan" class="font-mono-code">{{ rec.method }}</Badge>
          </td>
          <td class="max-w-md truncate px-4 py-3 font-mono-code text-slate-200">{{ rec.url }}</td>
          <td class="px-4 py-3">
            <Badge
              :variant="rec.status_code >= 200 && rec.status_code < 300 ? 'emerald' : rec.status_code === 429 || rec.status_code === 403 ? 'amber' : 'coral'"
              class="font-mono-code"
            >
              {{ rec.status_code }}
            </Badge>
          </td>
          <td class="px-4 py-3 font-mono-code text-slate-400">{{ rec.latency_ms }} ms</td>
          <td class="px-4 py-3">
            <div class="flex items-center gap-1.5">
              <Badge variant="emerald" class="text-[10px]">
                <Tag class="h-3 w-3" />
                <span>{{ rec.dye_header || 'X-GatePilot-Dye' }}</span>
              </Badge>
              <Badge v-if="rec.redacted !== false" variant="slate" class="text-[10px]">
                <Shield class="h-3 w-3 text-cyan-400" />
                <span>已脱敏</span>
              </Badge>
            </div>
          </td>
        </tr>
      </tbody>
    </Table>

    <!-- 全局流量分页栏 -->
    <div
      v-if="filteredRecords.length > 0"
      class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[#1E293B] bg-[#0F172A]/75 px-4 py-2.5 text-xs text-slate-400"
    >
      <div class="flex items-center gap-3">
        <span>
          共 <strong class="font-mono-code text-slate-200">{{ filteredRecords.length }}</strong> 条流量，
          第 <strong class="font-mono-code text-slate-200">{{ Math.min(currentPage, totalPages) }}</strong> /
          <strong class="font-mono-code text-slate-200">{{ totalPages }}</strong> 页
        </span>
        <select
          v-model.number="pageSize"
          class="h-7 rounded-lg border border-[#1E293B] bg-[#020617] px-2 font-mono-code text-xs text-slate-300 focus:border-cyan-500/60 focus:outline-none"
        >
          <option :value="25">25 条/页</option>
          <option :value="50">50 条/页</option>
          <option :value="100">100 条/页</option>
        </select>
      </div>
      <div class="flex items-center gap-1.5">
        <Button
          variant="outline"
          size="sm"
          class="h-7 px-2 text-xs"
          :disabled="currentPage <= 1"
          @click="currentPage = Math.max(1, currentPage - 1)"
        >
          <ChevronLeft class="h-3.5 w-3.5" />
          <span>上一页</span>
        </Button>
        <Button
          variant="outline"
          size="sm"
          class="h-7 px-2 text-xs"
          :disabled="currentPage >= totalPages"
          @click="currentPage = Math.min(totalPages, currentPage + 1)"
        >
          <span>下一页</span>
          <ChevronRight class="h-3.5 w-3.5" />
        </Button>
      </div>
    </div>

    <TrafficReplayDrawer
      :open="drawerOpen"
      :record="selectedRecord"
      @close="drawerOpen = false"
    />
  </div>
</template>
