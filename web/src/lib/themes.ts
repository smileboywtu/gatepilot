import { computed, ref } from 'vue'

export type ThemeId = 'mono-light' | 'stripe-indigo' | 'graphite-dark' | 'nord-slate'
export type SemanticKind = 'root' | 'goal' | 'intent' | 'fact' | 'hint' | 'finding'

export interface SemanticTone {
  accent: string
  bg: string
  border: string
  text: string
}

export interface ThemePreset {
  id: ThemeId
  name: string
  description: string
  isDark: boolean
  /** 侧边栏切换器展示的 3 个预览色块：[画布, 卡片, 主色] */
  swatches: [string, string, string]
  /** 探索图与播报板统一的 6 语义色板（起点/目标/意图/事实/提示/缺陷） */
  semantic: Record<SemanticKind, SemanticTone>
  /** ECharts / VueFlow 等 JS 渲染图表的集中式色板 */
  chart: {
    bg: string
    surface: string
    border: string
    grid: string
    text: string
    textMuted: string
    accent: string
    accentSecondary: string
    tooltipBg: string
    tooltipBorder: string
    tooltipText: string
    critical: string
    high: string
    medium: string
    low: string
    emerald: string
  }
}

const LIGHT_SEMANTIC: Record<SemanticKind, SemanticTone> = {
  root: { accent: '#18181B', bg: '#F4F4F5', border: '#A1A1AA', text: '#09090B' },
  goal: { accent: '#B45309', bg: '#FFFBEB', border: '#F59E0B', text: '#92400E' },
  intent: { accent: '#2563EB', bg: '#EFF6FF', border: '#93C5FD', text: '#1D4ED8' },
  fact: { accent: '#059669', bg: '#ECFDF5', border: '#6EE7B7', text: '#065F46' },
  hint: { accent: '#7C3AED', bg: '#F5F3FF', border: '#C4B5FD', text: '#5B21B6' },
  finding: { accent: '#DC2626', bg: '#FEF2F2', border: '#FCA5A5', text: '#B91C1C' },
}

const DARK_SEMANTIC: Record<SemanticKind, SemanticTone> = {
  root: { accent: '#E4E4E7', bg: '#27272A', border: '#52525B', text: '#F4F4F5' },
  goal: { accent: '#FBBF24', bg: 'rgba(245, 158, 11, 0.16)', border: 'rgba(251, 191, 36, 0.48)', text: '#FDE68A' },
  intent: { accent: '#60A5FA', bg: 'rgba(59, 130, 246, 0.16)', border: 'rgba(96, 165, 250, 0.48)', text: '#BFDBFE' },
  fact: { accent: '#34D399', bg: 'rgba(16, 185, 129, 0.16)', border: 'rgba(52, 211, 153, 0.48)', text: '#A7F3D0' },
  hint: { accent: '#A78BFA', bg: 'rgba(139, 92, 246, 0.18)', border: 'rgba(167, 139, 250, 0.48)', text: '#DDD6FE' },
  finding: { accent: '#F87171', bg: 'rgba(239, 68, 68, 0.18)', border: 'rgba(248, 113, 113, 0.48)', text: '#FECACA' },
}

/** 将播报分类统一映射到探索图的 6 语义色体系 */
export function broadcastCategoryToSemanticKind(category?: string): SemanticKind {
  switch ((category || '').toLowerCase()) {
    case 'goal':
      return 'goal'
    case 'intent':
    case 'planner':
      return 'intent'
    case 'fact':
    case 'asset':
      return 'fact'
    case 'human':
    case 'hint':
      return 'hint'
    case 'finding':
    case 'approval':
    case 'intercept':
      return 'finding'
    default:
      return 'root'
  }
}

export const THEME_PRESETS: ThemePreset[] = [
  {
    id: 'mono-light',
    name: '极简黑白',
    description: '高对比黑白灰，干净锐利（Vercel 风格）',
    isDark: false,
    swatches: ['#F3F4F6', '#FFFFFF', '#09090B'],
    semantic: LIGHT_SEMANTIC,
    chart: {
      bg: '#F3F4F6',
      surface: '#FFFFFF',
      border: '#D4D4D8',
      grid: '#E4E4E7',
      text: '#09090B',
      textMuted: '#52525B',
      accent: '#18181B',
      accentSecondary: '#71717A',
      tooltipBg: '#FFFFFF',
      tooltipBorder: '#D4D4D8',
      tooltipText: '#09090B',
      critical: '#DC2626',
      high: '#D97706',
      medium: '#2563EB',
      low: '#94A3B8',
      emerald: '#059669',
    },
  },
  {
    id: 'stripe-indigo',
    name: '靛蓝智白',
    description: '清透浅灰 + 深海墨 + 克制靛蓝（Stripe 风格）',
    isDark: false,
    swatches: ['#F5F7FA', '#FFFFFF', '#4F46E5'],
    semantic: LIGHT_SEMANTIC,
    chart: {
      bg: '#F5F7FA',
      surface: '#FFFFFF',
      border: '#D8E0EA',
      grid: '#E6ECF2',
      text: '#0A2540',
      textMuted: '#425466',
      accent: '#4F46E5',
      accentSecondary: '#94A3B8',
      tooltipBg: '#FFFFFF',
      tooltipBorder: '#D8E0EA',
      tooltipText: '#0A2540',
      critical: '#DC2626',
      high: '#D97706',
      medium: '#2563EB',
      low: '#94A3B8',
      emerald: '#059669',
    },
  },
  {
    id: 'graphite-dark',
    name: '沉静石墨',
    description: '克制中性深灰，无刺眼荧光（Linear Dark 风格）',
    isDark: true,
    swatches: ['#0E1015', '#171A21', '#F4F4F5'],
    semantic: DARK_SEMANTIC,
    chart: {
      bg: '#0E1015',
      surface: '#171A21',
      border: '#2B313E',
      grid: '#242934',
      text: '#F4F4F5',
      textMuted: '#A1A1AA',
      accent: '#E4E4E7',
      accentSecondary: '#71717A',
      tooltipBg: '#171A21',
      tooltipBorder: '#343B4B',
      tooltipText: '#F4F4F5',
      critical: '#F87171',
      high: '#FBBF24',
      medium: '#60A5FA',
      low: '#64748B',
      emerald: '#34D399',
    },
  },
  {
    id: 'nord-slate',
    name: '北欧夜蓝',
    description: '经典 Nord 低疲劳蓝灰暗色 + 冰川蓝点缀',
    isDark: true,
    swatches: ['#1E2430', '#262E3D', '#88C0D0'],
    semantic: DARK_SEMANTIC,
    chart: {
      bg: '#1E2430',
      surface: '#262E3D',
      border: '#3B4659',
      grid: '#313B4D',
      text: '#ECEFF4',
      textMuted: '#AEB8C9',
      accent: '#88C0D0',
      accentSecondary: '#64748B',
      tooltipBg: '#262E3D',
      tooltipBorder: '#434F65',
      tooltipText: '#ECEFF4',
      critical: '#F87171',
      high: '#FBBF24',
      medium: '#60A5FA',
      low: '#7B88A1',
      emerald: '#A3BE8C',
    },
  },
]

const STORAGE_KEY = 'gatepilot.theme'

function readInitialTheme(): ThemeId {
  if (typeof window === 'undefined') return 'mono-light'
  const saved = window.localStorage.getItem(STORAGE_KEY) as ThemeId | null
  if (saved && THEME_PRESETS.some((p) => p.id === saved)) {
    return saved
  }
  return 'mono-light'
}

const activeThemeId = ref<ThemeId>(readInitialTheme())

export function applyTheme(id: ThemeId) {
  activeThemeId.value = id
  if (typeof document !== 'undefined') {
    document.documentElement.setAttribute('data-theme', id)
  }
  if (typeof window !== 'undefined') {
    window.localStorage.setItem(STORAGE_KEY, id)
  }
}

export function initTheme() {
  applyTheme(activeThemeId.value)
}

export function useTheme() {
  const currentTheme = computed<ThemePreset>(
    () => THEME_PRESETS.find((p) => p.id === activeThemeId.value) ?? THEME_PRESETS[0],
  )
  return {
    themeId: activeThemeId,
    currentTheme,
    presets: THEME_PRESETS,
    setTheme: applyTheme,
  }
}
