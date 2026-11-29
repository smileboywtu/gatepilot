export const TOOL_CATEGORY_LABELS: Record<string, string> = {
  planner: '规划控制',
  recon: '测绘探测',
  probe: '协议探测',
  mail: '邮箱验证',
  graph: '图谱与证据',
  trace: '过程追踪',
  search: '网络搜索',
  mcp: 'MCP 扩展',
  deferred: '延迟工具',
}

export const TOOL_CATEGORY_ORDER: string[] = [
  'planner',
  'recon',
  'probe',
  'mail',
  'graph',
  'trace',
  'search',
  'mcp',
  'deferred',
]

export function getToolCategoryLabel(category?: string): string {
  if (!category) return '内置工具'
  const key = category.toLowerCase()
  return TOOL_CATEGORY_LABELS[key] ?? category
}

export function sortToolCategories(categories: string[]): string[] {
  return [...categories].sort((a, b) => {
    const ia = TOOL_CATEGORY_ORDER.indexOf(a.toLowerCase())
    const ib = TOOL_CATEGORY_ORDER.indexOf(b.toLowerCase())
    if (ia !== -1 && ib !== -1) return ia - ib
    if (ia !== -1) return -1
    if (ib !== -1) return 1
    return a.localeCompare(b)
  })
}
