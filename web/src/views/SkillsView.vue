<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  BookOpen,
  FileCode2,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Trash2,
  X,
} from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import Input from '@/components/ui/Input.vue'
import PageHeader from '@/components/ui/PageHeader.vue'
import { createSkill, deleteSkill, listSkills, updateSkill } from '@/api/client'
import type { SkillItem } from '@/api/types'

const DEFAULT_MARKDOWN_TEMPLATE = `# 技能目标

## 探测步骤
1. ...

## 判定标准
- ...
`

const loading = ref(false)
const saving = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')
const skills = ref<SkillItem[]>([])
const keyword = ref('')
const togglingId = ref<string | null>(null)
const deletingId = ref<string | null>(null)

const selectedSkillId = ref<string | null>(null)
const isCreating = ref(false)

// 内联编辑草稿
const formName = ref('')
const formCategory = ref('注册攻防')
const formDescription = ref('')
const formContent = ref('')
const formEnabled = ref(true)

const selectedSkill = computed<SkillItem | null>(() => {
  if (isCreating.value || !selectedSkillId.value) return null
  return skills.value.find((s) => s.id === selectedSkillId.value) ?? null
})

const enabledCount = computed(() => skills.value.filter((s) => s.enabled).length)

const filteredSkills = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return skills.value
  return skills.value.filter(
    (s) =>
      s.name.toLowerCase().includes(kw) ||
      (s.category || '').toLowerCase().includes(kw) ||
      (s.description || '').toLowerCase().includes(kw),
  )
})

const isDirty = computed(() => {
  if (isCreating.value) {
    return (
      formName.value.trim() !== '' ||
      formDescription.value.trim() !== '' ||
      formContent.value !== DEFAULT_MARKDOWN_TEMPLATE
    )
  }
  const s = selectedSkill.value
  if (!s) return false
  return (
    formName.value !== s.name ||
    formCategory.value !== (s.category || '') ||
    formDescription.value !== (s.description || '') ||
    formContent.value !== (s.content || '') ||
    formEnabled.value !== s.enabled
  )
})

const contentStats = computed(() => {
  const text = formContent.value || ''
  const chars = text.length
  const lines = text ? text.split('\n').length : 0
  return { chars, lines }
})

function syncFormFromSkill(skill: SkillItem) {
  formName.value = skill.name
  formCategory.value = skill.category || '注册攻防'
  formDescription.value = skill.description || ''
  formContent.value = skill.content || ''
  formEnabled.value = skill.enabled
}

function startCreate() {
  if (!isCreating.value && isDirty.value) {
    if (!window.confirm('当前技能有未保存的修改，新建将放弃更改，是否继续？')) return
  }
  isCreating.value = true
  selectedSkillId.value = null
  errorMsg.value = ''
  feedbackMsg.value = ''
  formName.value = ''
  formCategory.value = '自定义攻防'
  formDescription.value = ''
  formContent.value = DEFAULT_MARKDOWN_TEMPLATE
  formEnabled.value = true
}

function cancelCreate() {
  isCreating.value = false
  errorMsg.value = ''
  if (skills.value.length > 0) {
    selectedSkillId.value = skills.value[0].id
    syncFormFromSkill(skills.value[0])
  }
}

function selectSkill(skill: SkillItem) {
  if (!isCreating.value && selectedSkillId.value === skill.id) return
  if (isDirty.value) {
    if (!window.confirm('当前编辑内容尚未保存，切换将放弃更改，是否继续？')) return
  }
  isCreating.value = false
  selectedSkillId.value = skill.id
  syncFormFromSkill(skill)
  errorMsg.value = ''
  feedbackMsg.value = ''
}

function resetDraft() {
  if (isCreating.value) {
    cancelCreate()
    return
  }
  if (!selectedSkill.value) return
  syncFormFromSkill(selectedSkill.value)
  errorMsg.value = ''
}

async function loadSkills(preferredId?: string | null) {
  loading.value = true
  errorMsg.value = ''
  try {
    const list = await listSkills()
    skills.value = list

    if (isCreating.value && !preferredId) {
      return
    }

    const targetId = preferredId ?? selectedSkillId.value
    const found = targetId ? list.find((s) => s.id === targetId) : null
    if (found) {
      isCreating.value = false
      selectedSkillId.value = found.id
      syncFormFromSkill(found)
    } else if (list.length > 0) {
      isCreating.value = false
      selectedSkillId.value = list[0].id
      syncFormFromSkill(list[0])
    } else {
      selectedSkillId.value = null
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载技能列表失败'
  } finally {
    loading.value = false
  }
}

async function handleSave() {
  errorMsg.value = ''
  feedbackMsg.value = ''
  if (!formName.value.trim()) {
    errorMsg.value = '请填写技能名称'
    return
  }
  if (!formContent.value.trim()) {
    errorMsg.value = '请填写技能 Markdown 指导内容'
    return
  }

  saving.value = true
  try {
    const payload: Partial<SkillItem> = {
      name: formName.value.trim(),
      category: formCategory.value.trim() || '注册攻防',
      description: formDescription.value.trim(),
      content: formContent.value,
      enabled: formEnabled.value,
    }
    if (isCreating.value) {
      const created = await createSkill(payload)
      isCreating.value = false
      feedbackMsg.value = `已创建自定义技能「${payload.name}」`
      await loadSkills(created?.id ?? null)
    } else if (selectedSkill.value) {
      await updateSkill(selectedSkill.value.id, payload)
      feedbackMsg.value = `已保存技能「${payload.name}」`
      await loadSkills(selectedSkill.value.id)
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存技能失败'
  } finally {
    saving.value = false
  }
}

async function handleToggle(skill: SkillItem) {
  if (togglingId.value === skill.id) return
  togglingId.value = skill.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  const nextEnabled = !skill.enabled
  try {
    await updateSkill(skill.id, { ...skill, enabled: nextEnabled })
    skills.value = skills.value.map((s) => (s.id === skill.id ? { ...s, enabled: nextEnabled } : s))
    if (!isCreating.value && selectedSkillId.value === skill.id) {
      formEnabled.value = nextEnabled
    }
    feedbackMsg.value = `技能「${skill.name}」已${nextEnabled ? '启用' : '禁用'}`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '切换技能状态失败'
  } finally {
    togglingId.value = null
  }
}

async function handleDelete(skill: SkillItem) {
  if (skill.builtin || deletingId.value === skill.id) return
  if (!window.confirm(`确定删除自定义技能「${skill.name}」吗？此操作不可撤销。`)) return
  deletingId.value = skill.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    await deleteSkill(skill.id)
    feedbackMsg.value = `已删除自定义技能「${skill.name}」`
    if (selectedSkillId.value === skill.id) {
      selectedSkillId.value = null
    }
    await loadSkills(null)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '删除技能失败'
  } finally {
    deletingId.value = null
  }
}

onMounted(() => {
  loadSkills(null)
})
</script>

<template>
  <div class="space-y-4">
    <!-- 统一页头 -->
    <PageHeader
      title="攻防技能管理"
      subtitle="维护注册防护红队领域知识与方法论 Skill，已启用的技能将自动注入 Planner 与 Worker 上下文"
    >
      <template #badge>
        <Badge variant="emerald" class="font-mono-code text-[11px] tabular-nums">
          已启用 {{ enabledCount }} / {{ skills.length }}
        </Badge>
      </template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadSkills()">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
      </template>
    </PageHeader>

    <!-- 反馈提示条 -->
    <div
      v-if="errorMsg"
      class="flex items-center justify-between gap-2 rounded-lg border border-red-300 bg-red-50 px-3.5 py-2 text-xs text-red-700"
    >
      <span>{{ errorMsg }}</span>
      <button
        type="button"
        class="rounded p-0.5 text-red-600/80 hover:bg-red-100 hover:text-red-800 cursor-pointer"
        aria-label="关闭错误提示"
        @click="errorMsg = ''"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>
    <div
      v-if="feedbackMsg"
      class="flex items-center justify-between gap-2 rounded-lg border border-emerald-300 bg-emerald-50 px-3.5 py-2 text-xs text-emerald-800"
    >
      <span>{{ feedbackMsg }}</span>
      <button
        type="button"
        class="rounded p-0.5 text-emerald-700/80 hover:bg-emerald-100 hover:text-emerald-900 cursor-pointer"
        aria-label="关闭反馈提示"
        @click="feedbackMsg = ''"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>

    <!-- 主从分栏工作台 -->
    <div class="flex flex-col gap-4 lg:flex-row lg:items-start">
      <!-- 左侧技能列表轨 (w-72) -->
      <aside class="w-full lg:w-72 lg:shrink-0">
        <div class="overflow-hidden rounded-xl border border-neutral-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
          <!-- 搜索框 + 新建技能按钮 -->
          <div class="space-y-2 border-b border-neutral-200 p-2.5">
            <Button variant="primary" size="sm" class="w-full justify-center" @click="startCreate">
              <Plus class="h-3.5 w-3.5" />
              <span>新建技能</span>
            </Button>
            <div class="relative">
              <Search class="pointer-events-none absolute top-2.5 left-2.5 h-3.5 w-3.5 text-neutral-400" />
              <Input
                v-model="keyword"
                placeholder="搜索技能名称或分类..."
                class="h-8 pl-8 pr-7 text-xs"
              />
              <button
                v-if="keyword"
                type="button"
                class="absolute top-2 right-2 rounded p-0.5 text-neutral-400 hover:text-neutral-700 cursor-pointer"
                aria-label="清空搜索"
                @click="keyword = ''"
              >
                <X class="h-3 w-3" />
              </button>
            </div>
          </div>

          <!-- 技能列表 -->
          <div class="max-h-[calc(100vh-290px)] space-y-1 overflow-y-auto p-2">
            <!-- 新建草稿占位项 -->
            <div
              v-if="isCreating"
              class="relative rounded-lg border border-neutral-950 bg-neutral-950 px-3 py-2.5 text-white"
            >
              <div class="flex items-center justify-between gap-2">
                <span class="truncate text-xs font-semibold text-white">
                  {{ formName.trim() || '未命名新技能' }}
                </span>
                <Badge variant="amber" class="shrink-0 text-[10px]">新建中</Badge>
              </div>
              <div class="mt-1 text-[11px] text-neutral-300">
                {{ formCategory.trim() || '自定义攻防' }}
              </div>
            </div>

            <div
              v-if="!filteredSkills.length && !loading && !isCreating"
              class="px-3 py-8 text-center text-xs text-neutral-500"
            >
              {{ keyword ? '未找到匹配的技能' : '暂无技能配置' }}
            </div>

            <button
              v-for="skill in filteredSkills"
              :key="skill.id"
              type="button"
              class="group relative flex w-full flex-col gap-1.5 rounded-lg border px-3 py-2.5 text-left transition-all duration-150 cursor-pointer"
              :class="[
                !isCreating && selectedSkillId === skill.id
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-transparent bg-transparent text-neutral-700 hover:border-neutral-200 hover:bg-neutral-50',
                !skill.enabled && 'opacity-60',
              ]"
              @click="selectSkill(skill)"
            >
              <div class="flex items-center justify-between gap-2">
                <span
                  class="truncate text-xs font-semibold"
                  :class="!isCreating && selectedSkillId === skill.id ? 'text-white' : 'text-neutral-950'"
                >
                  {{ skill.name }}
                </span>

                <!-- 紧凑启停开关 -->
                <button
                  type="button"
                  role="switch"
                  :aria-checked="skill.enabled"
                  :aria-label="`${skill.enabled ? '禁用' : '启用'} ${skill.name}`"
                  :disabled="togglingId === skill.id"
                  class="relative inline-flex h-4 w-7 shrink-0 items-center rounded-full border transition-colors duration-150 disabled:opacity-50 cursor-pointer"
                  :class="
                    !isCreating && selectedSkillId === skill.id
                      ? skill.enabled
                        ? 'border-white bg-white'
                        : 'border-white/30 bg-white/15'
                      : skill.enabled
                        ? 'border-neutral-950 bg-neutral-950'
                        : 'border-neutral-300 bg-neutral-200'
                  "
                  @click.stop="handleToggle(skill)"
                >
                  <span
                    class="inline-block h-2.5 w-2.5 rounded-full transition-transform duration-150"
                    :class="
                      !isCreating && selectedSkillId === skill.id
                        ? skill.enabled
                          ? 'translate-x-3.5 bg-neutral-950'
                          : 'translate-x-0.5 bg-white/70'
                        : skill.enabled
                          ? 'translate-x-3.5 bg-white'
                          : 'translate-x-0.5 bg-white'
                    "
                  />
                </button>
              </div>

              <div class="flex flex-wrap items-center gap-1.5">
                <span
                  class="inline-flex items-center rounded-md border px-1.5 py-0 text-[10px] font-medium leading-4"
                  :class="
                    !isCreating && selectedSkillId === skill.id
                      ? 'border-white/25 bg-white/10 text-neutral-200'
                      : 'border-neutral-200 bg-neutral-100 text-neutral-700'
                  "
                >
                  {{ skill.category || '未分类' }}
                </span>
                <span
                  class="inline-flex items-center rounded-md border px-1.5 py-0 text-[10px] font-medium leading-4"
                  :class="
                    !isCreating && selectedSkillId === skill.id
                      ? 'border-white/25 bg-white/15 text-white'
                      : skill.builtin
                        ? 'border-neutral-300 bg-neutral-200/80 text-neutral-900'
                        : 'border-neutral-900 bg-neutral-900 text-white'
                  "
                >
                  {{ skill.builtin ? '内置' : '自定义' }}
                </span>
              </div>
            </button>
          </div>
        </div>
      </aside>

      <!-- 右侧内联编辑工作区 -->
      <section class="min-w-0 flex-1 overflow-hidden rounded-xl border border-neutral-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
        <EmptyState
          v-if="!selectedSkill && !isCreating"
          class="min-h-[480px] border-0"
          title="尚未选择攻防技能"
          description="从左侧选择一个技能查看或编辑，或点击「新建技能」添加自定义方法论"
        >
          <template #icon>
            <BookOpen class="h-5 w-5" />
          </template>
          <template #action>
            <Button variant="primary" size="sm" @click="startCreate">
              <Plus class="h-3.5 w-3.5" />
              <span>新建技能</span>
            </Button>
          </template>
        </EmptyState>

        <template v-else>
          <!-- 顶部操作栏 -->
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-neutral-200 bg-neutral-50/80 px-5 py-3.5">
            <div class="flex min-w-0 flex-wrap items-center gap-2.5">
              <h2 class="truncate text-base font-semibold text-neutral-950">
                {{ isCreating ? '新建自定义技能' : selectedSkill?.name }}
              </h2>
              <Badge
                v-if="isCreating"
                variant="cyan"
                class="text-[11px]"
              >
                自定义
              </Badge>
              <Badge
                v-else-if="selectedSkill"
                :variant="selectedSkill.builtin ? 'purple' : 'cyan'"
                class="text-[11px]"
              >
                {{ selectedSkill.builtin ? '内置技能' : '自定义技能' }}
              </Badge>

              <div class="ml-1 flex items-center gap-2 border-l border-neutral-200 pl-3">
                <button
                  type="button"
                  role="switch"
                  :aria-checked="formEnabled"
                  aria-label="启停当前技能"
                  class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors duration-150 cursor-pointer"
                  :class="
                    formEnabled
                      ? 'border-neutral-950 bg-neutral-950'
                      : 'border-neutral-300 bg-neutral-200'
                  "
                  @click="formEnabled = !formEnabled"
                >
                  <span
                    class="inline-block h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform duration-150"
                    :class="formEnabled ? 'translate-x-4' : 'translate-x-0.5'"
                  />
                </button>
                <span class="text-xs font-medium" :class="formEnabled ? 'text-neutral-950' : 'text-neutral-500'">
                  {{ formEnabled ? '已启用' : '已禁用' }}
                </span>
              </div>

              <Badge v-if="!isCreating && isDirty" variant="amber" class="text-[11px]">
                有未保存修改
              </Badge>
            </div>

            <div class="flex items-center gap-2">
              <Button
                v-if="!isCreating && selectedSkill && !selectedSkill.builtin"
                variant="destructive"
                size="sm"
                :disabled="deletingId === selectedSkill.id || saving"
                @click="handleDelete(selectedSkill)"
              >
                <Trash2 class="h-3.5 w-3.5" />
                <span>删除</span>
              </Button>

              <Button
                v-if="isCreating"
                variant="outline"
                size="sm"
                :disabled="saving"
                @click="cancelCreate"
              >
                <span>取消</span>
              </Button>
              <Button
                v-else
                variant="outline"
                size="sm"
                :disabled="!isDirty || saving"
                @click="resetDraft"
              >
                <RotateCcw class="h-3.5 w-3.5" />
                <span>重置</span>
              </Button>

              <Button
                variant="primary"
                size="sm"
                :disabled="saving || (!isCreating && !isDirty)"
                @click="handleSave"
              >
                <Save class="h-3.5 w-3.5" />
                <span>{{ saving ? '保存中...' : isCreating ? '创建技能' : '保存' }}</span>
              </Button>
            </div>
          </div>

          <!-- 元数据编辑区 -->
          <div class="border-b border-neutral-200 px-5 py-4">
            <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
              <div>
                <label class="mb-1.5 block text-xs font-medium text-neutral-700">
                  技能名称 <span class="text-red-600">*</span>
                </label>
                <Input
                  v-model="formName"
                  placeholder="例如：短信轰炸与图形码绕过检查"
                  class="h-8.5 text-xs"
                />
              </div>
              <div>
                <label class="mb-1.5 block text-xs font-medium text-neutral-700">分类标签</label>
                <Input
                  v-model="formCategory"
                  placeholder="例如：频控对抗 / 人机验证 / 资产测绘"
                  class="h-8.5 text-xs"
                />
              </div>
              <div class="sm:col-span-2">
                <label class="mb-1.5 block text-xs font-medium text-neutral-700">简要说明</label>
                <Input
                  v-model="formDescription"
                  placeholder="一句话概括该技能的适用场景、探测目标与前置条件"
                  class="h-8.5 text-xs"
                />
              </div>
            </div>
          </div>

          <!-- 全高 Markdown 内容编辑器 -->
          <div class="space-y-2 p-5">
            <div class="flex items-center justify-between gap-2">
              <label class="flex items-center gap-1.5 text-xs font-medium text-neutral-700">
                <FileCode2 class="h-3.5 w-3.5 text-neutral-700" />
                <span>技能 Markdown 内容 <span class="text-red-600">*</span></span>
              </label>
              <span class="font-mono-code text-[11px] text-neutral-500 tabular-nums">
                {{ contentStats.chars.toLocaleString() }} 字符 · {{ contentStats.lines }} 行
              </span>
            </div>

            <textarea
              v-model="formContent"
              placeholder="使用 Markdown 编写注册防护探测方法论、绕过检查清单与证据判定标准..."
              class="min-h-[420px] w-full resize-y rounded-xl border border-neutral-300 bg-white p-4 font-mono-code text-xs leading-relaxed text-neutral-950 placeholder:text-neutral-400 transition-colors focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
            />
          </div>
        </template>
      </section>
    </div>
  </div>
</template>
