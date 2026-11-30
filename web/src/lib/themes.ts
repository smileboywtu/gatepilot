import { computed, ref } from 'vue'

export type ThemeId = 'mono-light' | 'warm-paper' | 'slate-light' | 'graphite-dark'

export interface ThemePreset {
  id: ThemeId
  name: string
  description: string
  isDark: boolean
  /** 侧边栏切换器展示的 3 个预览色块：[画布, 卡片, 主色] */
  swatches: [string, string, string]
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

export const THEME_PRESETS: ThemePreset[] = [
  {
    id: 'mono-light',
    name: '极简黑白',
    description: '高对比黑白灰，干净锐利',
    isDark: false,
    swatches: ['#F3F4F6', '#FFFFFF', '#09090B'],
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
    id: 'warm-paper',
    name: '暖纸米白',
    description: '低眩光暖灰纸张，久看不累',
    isDark: false,
    swatches: ['#EFECE6', '#FAF8F4', '#1C1917'],
    chart: {
      bg: '#EFECE6',
      surface: '#FAF8F4',
      border: '#D6D1C7',
      grid: '#E5E0D6',
      text: '#1C1917',
      textMuted: '#57534E',
      accent: '#292524',
      accentSecondary: '#78716C',
      tooltipBg: '#FAF8F4',
      tooltipBorder: '#D6D1C7',
      tooltipText: '#1C1917',
      critical: '#B91C1C',
      high: '#B45309',
      medium: '#1D4ED8',
      low: '#A8A29E',
      emerald: '#047857',
    },
  },
  {
    id: 'slate-light',
    name: '清冷石板',
    description: '专业商务灰蓝，清爽利落',
    isDark: false,
    swatches: ['#E8EEF5', '#FFFFFF', '#1E3A8A'],
    chart: {
      bg: '#E8EEF5',
      surface: '#FFFFFF',
      border: '#CBD5E1',
      grid: '#E2E8F0',
      text: '#0F172A',
      textMuted: '#475569',
      accent: '#1E3A8A',
      accentSecondary: '#64748B',
      tooltipBg: '#FFFFFF',
      tooltipBorder: '#CBD5E1',
      tooltipText: '#0F172A',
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
    description: '克制中性深灰，无刺眼荧光',
    isDark: true,
    swatches: ['#0E1015', '#171A21', '#F4F4F5'],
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
