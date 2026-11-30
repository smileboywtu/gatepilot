import { computed, ref } from 'vue'

export type ThemeId = 'mono-light' | 'stripe-indigo' | 'graphite-dark' | 'nord-slate'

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
    description: '高对比黑白灰，干净锐利（Vercel 风格）',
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
    id: 'stripe-indigo',
    name: '靛蓝智白',
    description: '清透浅灰 + 深海墨 + 克制靛蓝（Stripe 风格）',
    isDark: false,
    swatches: ['#F5F7FA', '#FFFFFF', '#4F46E5'],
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
