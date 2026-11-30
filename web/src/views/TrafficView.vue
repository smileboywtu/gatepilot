<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Radio, RefreshCw, Search, Shield, Tag } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import PageHeader from '@/components/ui/PageHeader.vue'
import FilterBar from '@/components/ui/FilterBar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import PaginationBar from '@/components/ui/PaginationBar.vue'
import TrafficReplayDrawer from '@/components/TrafficReplayDrawer.vue'
import { listTrafficPage } from '@/api/client'
import { formatTime } from '@/lib/utils'
import type { TrafficRecord } from '@/api/types'

const loading = ref(false)
const records = ref<TrafficRecord[]>([])
const totalCount = ref(0)
const keyword = ref('')
const methodFilter = ref('all')
const statusFilter = ref('all')
const selectedRecord = ref<TrafficRecord | null>(null)
const drawerOpen = ref(false)
const currentPage = ref(1)
const pageSize = ref(25)
let searchTimer: ReturnType<typeof setTimeout> | null = null

async function loadTraffic() {
  loading.value = true
  try {
    const res = await listTrafficPage({
      page: currentPage.value,
      pageSize: pageSize.value,
      search: keyword.value,
      method: methodFilter.value,
    })
    records.value = res.records
    totalCount.value = res.total
  } finally {
    loading.value = false
  }
}

const filteredRecords = computed(() => {
  return records.value.filter((rec) => {
    if (statusFilter.value === '2xx' && (rec.status_code < 200 || rec.status_code >= 300)) return false
    if (statusFilter.value === '429_403' && rec.status_code !== 429 && rec.status_code !== 403) return false
    if (statusFilter.value === '4xx_5xx' && rec.status_code < 400) return false
    return true
  })
})

const paginatedRecords = computed(() => filteredRecords.value)

watch([methodFilter, pageSize], () => {
  currentPage.value = 1
  loadTraffic()
})

watch(keyword, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    currentPage.value = 1
    loadTraffic()
  }, 250)
})

watch(currentPage, () => {
  loadTraffic()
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
    <PageHeader
      title="全局流量录制"
      subtitle="检索所有经由安全护栏发出的染色探测请求与脱敏响应，支持单条展开详情与 cURL 回放"
    >
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadTraffic">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
      </template>
    </PageHeader>

    <!-- 检索与过滤栏 -->
    <FilterBar>
      <div class="inline-flex rounded-lg border border-neutral-200 bg-neutral-100 p-1 text-xs">
        <button
          v-for="m in ['all', 'GET', 'POST', 'PUT']"
          :key="m"
          type="button"
          class="rounded-md px-2.5 py-1 font-medium transition-colors cursor-pointer"
          :class="
            methodFilter === m
              ? 'bg-neutral-950 text-white shadow-xs'
              : 'text-neutral-600 hover:bg-white hover:text-neutral-950'
          "
          @click="methodFilter = m"
        >
          {{ m === 'all' ? '全部方法' : m }}
        </button>
      </div>

      <div class="inline-flex rounded-lg border border-neutral-200 bg-neutral-100 p-1 text-xs">
        <button
          v-for="s in [
            { id: 'all', label: '全部状态' },
            { id: '2xx', label: '2xx 放行' },
            { id: '429_403', label: '429/403 拦截' },
            { id: '4xx_5xx', label: '4xx/5xx 异常' },
          ]"
          :key="s.id"
          type="button"
          class="rounded-md px-2.5 py-1 font-medium transition-colors cursor-pointer"
          :class="
            statusFilter === s.id
              ? 'bg-neutral-950 text-white shadow-xs'
              : 'text-neutral-600 hover:bg-white hover:text-neutral-950'
          "
          @click="statusFilter = s.id"
        >
          {{ s.label }}
        </button>
      </div>

      <template #actions>
        <div class="relative w-full sm:w-80">
          <Search class="pointer-events-none absolute top-2.5 left-3 h-4 w-4 text-neutral-400" />
          <Input v-model="keyword" placeholder="检索 URL、任务 ID 或请求/响应正文..." class="pl-9" />
        </div>
      </template>
    </FilterBar>

    <EmptyState
      v-if="!filteredRecords.length"
      :title="records.length ? '未找到匹配的流量记录' : '暂无染色流量记录'"
      description="启动评估任务后，AI Worker 发起的每一次 HTTP 探测都会自动染色、脱敏并归档于此。"
    >
      <template #icon>
        <Radio class="h-5 w-5" />
      </template>
    </EmptyState>

    <Card v-else :padded="false" class="overflow-hidden">
      <div class="w-full overflow-x-auto">
        <table class="w-full table-fixed border-collapse text-left text-sm">
          <thead class="border-b border-neutral-200 bg-neutral-100/80 text-xs font-semibold text-neutral-700">
            <tr>
              <th class="w-[16%] px-4 py-3 font-semibold">时间</th>
              <th class="w-[9%] px-4 py-3 font-semibold">方法</th>
              <th class="w-[37%] px-4 py-3 font-semibold">目标 URL</th>
              <th class="w-[10%] px-4 py-3 font-semibold">状态码</th>
              <th class="w-[9%] px-4 py-3 font-semibold">耗时</th>
              <th class="w-[19%] px-4 py-3 font-semibold">染色与脱敏</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-neutral-200 bg-white text-xs">
            <tr
              v-for="rec in paginatedRecords"
              :key="rec.id"
              class="h-12 cursor-pointer transition-colors hover:bg-neutral-50"
              @click="openReplay(rec)"
            >
              <td class="px-4 py-2 align-middle font-mono-code text-[11px] text-neutral-500 tabular-nums">
                {{ formatTime(rec.created_at) }}
              </td>
              <td class="px-4 py-2 align-middle">
                <Badge variant="cyan" class="font-mono-code">{{ rec.method }}</Badge>
              </td>
              <td class="truncate px-4 py-2 align-middle font-mono-code text-neutral-950" :title="rec.url">
                {{ rec.url }}
              </td>
              <td class="px-4 py-2 align-middle">
                <Badge
                  :variant="rec.status_code >= 200 && rec.status_code < 300 ? 'emerald' : rec.status_code === 429 || rec.status_code === 403 ? 'amber' : 'coral'"
                  class="font-mono-code"
                >
                  {{ rec.status_code }}
                </Badge>
              </td>
              <td class="px-4 py-2 align-middle font-mono-code text-neutral-600 tabular-nums">
                {{ rec.latency_ms }} ms
              </td>
              <td class="px-4 py-2 align-middle">
                <div class="flex items-center gap-1.5 overflow-hidden">
                  <Badge variant="emerald" class="max-w-[130px] truncate text-[10px]">
                    <Tag class="h-3 w-3 shrink-0" />
                    <span class="truncate">{{ rec.dye_header || 'X-GatePilot-Dye' }}</span>
                  </Badge>
                  <Badge v-if="rec.redacted !== false" variant="slate" class="shrink-0 text-[10px]">
                    <Shield class="h-3 w-3 text-neutral-700" />
                    <span>已脱敏</span>
                  </Badge>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <PaginationBar
        v-if="totalCount > 0"
        :page="currentPage"
        :page-size="pageSize"
        :total="totalCount"
        :loading="loading"
        @update:page="currentPage = $event"
      />
    </Card>

    <TrafficReplayDrawer
      :open="drawerOpen"
      :record="selectedRecord"
      @close="drawerOpen = false"
    />
  </div>
</template>
