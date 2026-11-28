<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { BookOpen, Edit3, Plus, RefreshCw, Save, Search, Trash2 } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Dialog from '@/components/ui/Dialog.vue'
import { createSkill, deleteSkill, listSkills, updateSkill } from '@/api/client'
import type { SkillItem } from '@/api/types'

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')
const skills = ref<SkillItem[]>([])
const keyword = ref('')
const togglingId = ref<string | null>(null)
const deletingId = ref<string | null>(null)

// 新建/编辑弹窗
const modalOpen = ref(false)
const editingSkill = ref<SkillItem | null>(null)
const saving = ref(false)
const modalError = ref('')

const formName = ref('')
const formCategory = ref('注册攻防')
const formDescription = ref('')
const formContent = ref('')
const formEnabled = ref(true)

async function loadSkills() {
  loading.value = true
  errorMsg.value = ''
  try {
    skills.value = await listSkills()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载技能列表失败'
  } finally {
    loading.value = false
  }
}

const filteredSkills = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return skills.value
  return skills.value.filter(
    (s) =>
      s.name.toLowerCase().includes(kw) ||
      s.category.toLowerCase().includes(kw) ||
      s.description.toLowerCase().includes(kw),
  )
})

function openCreate() {
  editingSkill.value = null
  modalError.value = ''
  formName.value = ''
  formCategory.value = '自定义攻防'
  formDescription.value = ''
  formContent.value = '# 技能目标\n\n## 探测步骤\n1. ...\n\n## 判定标准\n- ...\n'
  formEnabled.value = true
  modalOpen.value = true
}

function openEdit(skill: SkillItem) {
  editingSkill.value = skill
  modalError.value = ''
  formName.value = skill.name
  formCategory.value = skill.category
  formDescription.value = skill.description
  formContent.value = skill.content
  formEnabled.value = skill.enabled
  modalOpen.value = true
}

async function handleSave() {
  modalError.value = ''
  if (!formName.value.trim()) {
    modalError.value = '请填写技能名称'
    return
  }
  if (!formContent.value.trim()) {
    modalError.value = '请填写技能 Markdown 指导内容'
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
    if (editingSkill.value) {
      await updateSkill(editingSkill.value.id, payload)
      feedbackMsg.value = `已更新技能「${payload.name}」`
    } else {
      await createSkill(payload)
      feedbackMsg.value = `已创建自定义技能「${payload.name}」`
    }
    modalOpen.value = false
    await loadSkills()
  } catch (err) {
    modalError.value = err instanceof Error ? err.message : '保存技能失败'
  } finally {
    saving.value = false
  }
}

async function handleToggle(skill: SkillItem) {
  togglingId.value = skill.id
  errorMsg.value = ''
  try {
    await updateSkill(skill.id, { ...skill, enabled: !skill.enabled })
    await loadSkills()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '切换技能状态失败'
  } finally {
    togglingId.value = null
  }
}

async function handleDelete(skill: SkillItem) {
  if (skill.builtin) return
  if (!window.confirm(`确定删除自定义技能「${skill.name}」吗？`)) return
  deletingId.value = skill.id
  errorMsg.value = ''
  try {
    await deleteSkill(skill.id)
    feedbackMsg.value = `已删除自定义技能「${skill.name}」`
    await loadSkills()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '删除技能失败'
  } finally {
    deletingId.value = null
  }
}

onMounted(() => {
  loadSkills()
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">攻防技能管理（Skills）</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          维护注册防护红队领域知识与方法论 Skill，已启用的技能将自动注入 Planner 与 Worker 推理上下文
        </p>
      </div>
      <div class="flex items-center gap-2">
        <Badge variant="emerald">
          已启用 {{ skills.filter((s) => s.enabled).length }} / {{ skills.length }}
        </Badge>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadSkills">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="openCreate">
          <Plus class="h-4 w-4" />
          <span>新建自定义技能</span>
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

    <div class="relative max-w-sm">
      <Search class="pointer-events-none absolute top-2.5 left-3 h-3.5 w-3.5 text-slate-500" />
      <Input v-model="keyword" placeholder="搜索技能名称、分类或说明..." class="pl-8" />
    </div>

    <div class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
      <Card
        v-for="skill in filteredSkills"
        :key="skill.id"
        class="flex flex-col justify-between space-y-3.5 transition-colors"
        :class="!skill.enabled ? 'opacity-65' : 'hover:border-cyan-500/35'"
      >
        <div class="space-y-3">
          <div class="flex items-start justify-between gap-2">
            <div class="min-w-0 space-y-1">
              <div class="flex items-center gap-2">
                <BookOpen class="h-4 w-4 shrink-0 text-cyan-400" />
                <span class="truncate text-sm font-semibold text-slate-100">{{ skill.name }}</span>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <Badge variant="cyan" class="text-[10px]">{{ skill.category }}</Badge>
                <Badge :variant="skill.builtin ? 'purple' : 'slate'" class="text-[10px]">
                  {{ skill.builtin ? '内置技能' : '自定义' }}
                </Badge>
              </div>
            </div>

            <button
              type="button"
              role="switch"
              :aria-checked="skill.enabled"
              :disabled="togglingId === skill.id"
              class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
              :class="
                skill.enabled
                  ? 'border-emerald-500/60 bg-emerald-500/30'
                  : 'border-[#334155] bg-[#020617]'
              "
              @click="handleToggle(skill)"
            >
              <span
                class="inline-block h-3.5 w-3.5 rounded-full transition-transform"
                :class="skill.enabled ? 'translate-x-4 bg-emerald-300' : 'translate-x-0.5 bg-slate-500'"
              />
            </button>
          </div>

          <p class="text-xs leading-relaxed text-slate-400">{{ skill.description }}</p>

          <pre class="max-h-24 overflow-hidden rounded-lg border border-[#1E293B] bg-[#020617]/80 p-2.5 whitespace-pre-wrap font-mono-code text-[11px] text-slate-400">{{
            skill.content
          }}</pre>
        </div>

        <div class="flex items-center justify-end gap-1.5 border-t border-[#1E293B] pt-3">
          <Button variant="ghost" size="sm" @click="openEdit(skill)">
            <Edit3 class="h-3.5 w-3.5" />
            <span>编辑内容</span>
          </Button>
          <Button
            v-if="!skill.builtin"
            variant="ghost"
            size="sm"
            class="text-red-400 hover:bg-red-500/10 hover:text-red-300"
            :disabled="deletingId === skill.id"
            @click="handleDelete(skill)"
          >
            <Trash2 class="h-3.5 w-3.5" />
            <span>删除</span>
          </Button>
        </div>
      </Card>
    </div>

    <!-- 新建 / 编辑 Skill 弹窗 -->
    <Dialog
      :open="modalOpen"
      :title="editingSkill ? `编辑技能 · ${editingSkill.name}` : '新建自定义攻防技能'"
      description="使用 Markdown 编写注册防护探测方法论、绕过检查清单与证据判定标准"
      max-width-class="max-w-3xl"
      @close="modalOpen = false"
    >
      <div class="space-y-4">
        <div
          v-if="modalError"
          class="rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-2.5 text-xs text-red-300"
        >
          {{ modalError }}
        </div>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">技能名称 <span class="text-red-400">*</span></label>
            <Input v-model="formName" placeholder="例如：短信轰炸与图形码绕过检查" />
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">分类标签</label>
            <Input v-model="formCategory" placeholder="例如：频控对抗 / 人机验证 / 资产测绘" />
          </div>
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">简要说明</label>
            <Input v-model="formDescription" placeholder="一句话概括该技能的适用场景与探测目标" />
          </div>
        </div>

        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-200">技能 Markdown 内容 <span class="text-red-400">*</span></label>
          <textarea
            v-model="formContent"
            rows="12"
            class="w-full rounded-xl border border-[#1E293B] bg-[#020617] p-3 font-mono-code text-xs leading-relaxed text-slate-100 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
          />
        </div>
      </div>

      <template #footer>
        <Button variant="outline" @click="modalOpen = false">取消</Button>
        <Button variant="primary" :disabled="saving" @click="handleSave">
          <Save class="h-4 w-4" />
          <span>{{ saving ? '保存中...' : '保存技能' }}</span>
        </Button>
      </template>
    </Dialog>
  </div>
</template>
