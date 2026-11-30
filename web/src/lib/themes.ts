import { computed, ref } from 'vue'

export type ThemeId = 'mono-light' | 'stripe-indigo' | 'graphite-dark' | 'nord-slate'
export type SemanticKind = 'root' | 'goal' | 'intent' | 'fact' | 'hint' | 'finding'

export interface SemanticTone {
  accent: string
  bg: string
  border: string
  text: string
}

export interface GraphThemeTokens {
  bg: string
  surface: string
  gridDot: string
  labelBg: string
  handleBg: string
  handleBorder: string
  edgeCompany: string
  edgeDomain: string
  edgeUrl: string
  edgeDefense: string
  edgeDefault: string
  edgeHint: string
  edgeTested: string
  edgeUntested: string
  edgeFinding: string
  edgeProve: string
  edgeRunning: string
  edgeDimmed: string
  edgeOpacity: number
  edgeDimOpacity: number
  widthCompany: number
  widthDomain: number
  widthUrl: number
  widthDefense: number
  widthDefault: number
  widthEmphasis: number
  nodeStroke: string
  nodeStrokeCompany: string
  nodeStrokeDomain: string
  nodeStrokeTested: string
  nodeStrokeUntested: string
  nodeStrokeFinding: string
  nodeStrokeDefense: string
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
  /** 探索图与资产拓扑图的集中式连线/描边回退 Token（运行时优先读取 themes.css 中的 --gp-graph-* CSS 变量） */
  graph: GraphThemeTokens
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
    graph: {
      bg: '#F3F4F6',
      surface: '#FFFFFF',
      gridDot: '#CBD5E1',
      labelBg: 'rgba(255, 255, 255, 0.94)',
      handleBg: '#3F3F46',
      handleBorder: '#FFFFFF',
      edgeCompany: '#18181B',
      edgeDomain: '#2563EB',
      edgeUrl: '#0F766E',
      edgeDefense: '#7C3AED',
      edgeDefault: '#52525B',
      edgeHint: '#7C3AED',
      edgeTested: '#047857',
      edgeUntested: '#64748B',
      edgeFinding: '#DC2626',
      edgeProve: '#B45309',
      edgeRunning: '#18181B',
      edgeDimmed: '#A1A1AA',
      edgeOpacity: 0.94,
      edgeDimOpacity: 0.2,
      widthCompany: 2.6,
      widthDomain: 2,
      widthUrl: 1.8,
      widthDefense: 1.8,
      widthDefault: 1.8,
      widthEmphasis: 2.4,
      nodeStroke: '#71717A',
      nodeStrokeCompany: '#18181B',
      nodeStrokeDomain: '#2563EB',
      nodeStrokeTested: '#047857',
      nodeStrokeUntested: '#64748B',
      nodeStrokeFinding: '#DC2626',
      nodeStrokeDefense: '#7C3AED',
    },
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
    graph: {
      bg: '#F5F7FA',
      surface: '#FFFFFF',
      gridDot: '#C3CEDB',
      labelBg: 'rgba(255, 255, 255, 0.94)',
      handleBg: '#304254',
      handleBorder: '#FFFFFF',
      edgeCompany: '#0A2540',
      edgeDomain: '#4F46E5',
      edgeUrl: '#0284C7',
      edgeDefense: '#7C3AED',
      edgeDefault: '#425466',
      edgeHint: '#7C3AED',
      edgeTested: '#047857',
      edgeUntested: '#52667A',
      edgeFinding: '#DC2626',
      edgeProve: '#B45309',
      edgeRunning: '#4F46E5',
      edgeDimmed: '#9FB0C3',
      edgeOpacity: 0.94,
      edgeDimOpacity: 0.2,
      widthCompany: 2.6,
      widthDomain: 2,
      widthUrl: 1.8,
      widthDefense: 1.8,
      widthDefault: 1.8,
      widthEmphasis: 2.4,
      nodeStroke: '#52667A',
      nodeStrokeCompany: '#0A2540',
      nodeStrokeDomain: '#4F46E5',
      nodeStrokeTested: '#047857',
      nodeStrokeUntested: '#52667A',
      nodeStrokeFinding: '#DC2626',
      nodeStrokeDefense: '#7C3AED',
    },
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
    graph: {
      bg: '#0E1015',
      surface: '#171A21',
      gridDot: '#3A4252',
      labelBg: 'rgba(23, 26, 33, 0.92)',
      handleBg: '#D4D4D8',
      handleBorder: '#171A21',
      edgeCompany: '#E4E4E7',
      edgeDomain: '#60A5FA',
      edgeUrl: '#2DD4BF',
      edgeDefense: '#C084FC',
      edgeDefault: '#9CA3AF',
      edgeHint: '#A78BFA',
      edgeTested: '#34D399',
      edgeUntested: '#94A3B8',
      edgeFinding: '#F87171',
      edgeProve: '#FBBF24',
      edgeRunning: '#F4F4F5',
      edgeDimmed: '#52525B',
      edgeOpacity: 0.94,
      edgeDimOpacity: 0.22,
      widthCompany: 2.6,
      widthDomain: 2,
      widthUrl: 1.8,
      widthDefense: 1.8,
      widthDefault: 1.8,
      widthEmphasis: 2.4,
      nodeStroke: '#71717A',
      nodeStrokeCompany: '#E4E4E7',
      nodeStrokeDomain: '#60A5FA',
      nodeStrokeTested: '#34D399',
      nodeStrokeUntested: '#94A3B8',
      nodeStrokeFinding: '#F87171',
      nodeStrokeDefense: '#C084FC',
    },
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
    graph: {
      bg: '#1E2430',
      surface: '#262E3D',
      gridDot: '#4C5A72',
      labelBg: 'rgba(38, 46, 61, 0.92)',
      handleBg: '#D8DEE9',
      handleBorder: '#262E3D',
      edgeCompany: '#ECEFF4',
      edgeDomain: '#88C0D0',
      edgeUrl: '#8FBCBB',
      edgeDefense: '#C8A2C8',
      edgeDefault: '#A5B4CB',
      edgeHint: '#C4B5FD',
      edgeTested: '#A3BE8C',
      edgeUntested: '#9FB0C7',
      edgeFinding: '#F87171',
      edgeProve: '#EBCB8B',
      edgeRunning: '#88C0D0',
      edgeDimmed: '#5B6880',
      edgeOpacity: 0.94,
      edgeDimOpacity: 0.22,
      widthCompany: 2.6,
      widthDomain: 2,
      widthUrl: 1.8,
      widthDefense: 1.8,
      widthDefault: 1.8,
      widthEmphasis: 2.4,
      nodeStroke: '#7B88A1',
      nodeStrokeCompany: '#ECEFF4',
      nodeStrokeDomain: '#88C0D0',
      nodeStrokeTested: '#A3BE8C',
      nodeStrokeUntested: '#9FB0C7',
      nodeStrokeFinding: '#F87171',
      nodeStrokeDefense: '#C8A2C8',
    },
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

/** 从 themes.css 动态读取当前主题的 --gp-graph-* Token（Canvas / SVG marker 均无硬编码） */
export function readGraphThemeTokens(preset: ThemePreset): GraphThemeTokens {
  const fb = preset.graph
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return fb
  }
  const style = window.getComputedStyle(document.documentElement)
  const str = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback
  const num = (name: string, fallback: number) => {
    const raw = Number.parseFloat(style.getPropertyValue(name).trim())
    return Number.isFinite(raw) ? raw : fallback
  }
  return {
    bg: str('--gp-graph-bg', fb.bg),
    surface: str('--gp-graph-surface', fb.surface),
    gridDot: str('--gp-graph-grid-dot', fb.gridDot),
    labelBg: str('--gp-graph-label-bg', fb.labelBg),
    handleBg: str('--gp-graph-handle-bg', fb.handleBg),
    handleBorder: str('--gp-graph-handle-border', fb.handleBorder),
    edgeCompany: str('--gp-graph-edge-company', fb.edgeCompany),
    edgeDomain: str('--gp-graph-edge-domain', fb.edgeDomain),
    edgeUrl: str('--gp-graph-edge-url', fb.edgeUrl),
    edgeDefense: str('--gp-graph-edge-defense', fb.edgeDefense),
    edgeDefault: str('--gp-graph-edge-default', fb.edgeDefault),
    edgeHint: str('--gp-graph-edge-hint', fb.edgeHint),
    edgeTested: str('--gp-graph-edge-tested', fb.edgeTested),
    edgeUntested: str('--gp-graph-edge-untested', fb.edgeUntested),
    edgeFinding: str('--gp-graph-edge-finding', fb.edgeFinding),
    edgeProve: str('--gp-graph-edge-prove', fb.edgeProve),
    edgeRunning: str('--gp-graph-edge-running', fb.edgeRunning),
    edgeDimmed: str('--gp-graph-edge-dimmed', fb.edgeDimmed),
    edgeOpacity: num('--gp-graph-edge-opacity', fb.edgeOpacity),
    edgeDimOpacity: num('--gp-graph-edge-dim-opacity', fb.edgeDimOpacity),
    widthCompany: num('--gp-graph-width-company', fb.widthCompany),
    widthDomain: num('--gp-graph-width-domain', fb.widthDomain),
    widthUrl: num('--gp-graph-width-url', fb.widthUrl),
    widthDefense: num('--gp-graph-width-defense', fb.widthDefense),
    widthDefault: num('--gp-graph-width-default', fb.widthDefault),
    widthEmphasis: num('--gp-graph-width-emphasis', fb.widthEmphasis),
    nodeStroke: str('--gp-graph-node-stroke', fb.nodeStroke),
    nodeStrokeCompany: str('--gp-graph-node-stroke-company', fb.nodeStrokeCompany),
    nodeStrokeDomain: str('--gp-graph-node-stroke-domain', fb.nodeStrokeDomain),
    nodeStrokeTested: str('--gp-graph-node-stroke-tested', fb.nodeStrokeTested),
    nodeStrokeUntested: str('--gp-graph-node-stroke-untested', fb.nodeStrokeUntested),
    nodeStrokeFinding: str('--gp-graph-node-stroke-finding', fb.nodeStrokeFinding),
    nodeStrokeDefense: str('--gp-graph-node-stroke-defense', fb.nodeStrokeDefense),
  }
}

export function useTheme() {
  const currentTheme = computed<ThemePreset>(
    () => THEME_PRESETS.find((p) => p.id === activeThemeId.value) ?? THEME_PRESETS[0],
  )
  const graphTokens = computed<GraphThemeTokens>(() => readGraphThemeTokens(currentTheme.value))
  return {
    themeId: activeThemeId,
    currentTheme,
    graphTokens,
    presets: THEME_PRESETS,
    setTheme: applyTheme,
  }
}
