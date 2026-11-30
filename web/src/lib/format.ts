/**
 * 全站统一的 Token 数量格式化工具。
 *
 * 规则：
 * - 非法 / <= 0：返回 "0"
 * - >= 1,000,000,000 (1B)：使用 B（< 10B 保留最多 2 位小数，否则 1 位小数）
 * - >= 1,000,000 (1M)：使用 M（< 10M 保留最多 2 位小数，否则 1 位小数）
 * - >= 1,000 (1K)：使用 K（保留最多 1 位小数）
 * - < 1,000：原样整数
 *
 * 所有带单位的小数会自动剔除末尾无效的 0（如 12.0M -> 12M，4.50M -> 4.5M）。
 */

function trimFixed(value: number, digits: number): string {
  return value.toFixed(digits).replace(/\.0+$/, '').replace(/(\.\d*?[1-9])0+$/, '$1')
}

export function normalizeTokenCount(n?: number | null): number {
  if (typeof n !== 'number' || !Number.isFinite(n)) return 0
  return Math.max(0, Math.round(n))
}

export function formatTokens(n?: number | null): string {
  const v = normalizeTokenCount(n)
  if (v === 0) return '0'
  if (v >= 1_000_000_000) {
    const scaled = v / 1_000_000_000
    return `${trimFixed(scaled, scaled < 10 ? 2 : 1)}B`
  }
  if (v >= 1_000_000) {
    const scaled = v / 1_000_000
    return `${trimFixed(scaled, scaled < 10 ? 2 : 1)}M`
  }
  if (v >= 1_000) {
    const scaled = v / 1_000
    return `${trimFixed(scaled, 1)}K`
  }
  return String(v)
}

/**
 * 返回带千分位分隔符的精确整数字符串，例如 "12,345,678"。
 */
export function formatTokensExact(n?: number | null): string {
  return normalizeTokenCount(n).toLocaleString('en-US')
}

/**
 * 返回「人类可读值（精确值）」组合文案，适用于悬停 title 与图表 Tooltip。
 * 例：12345678 -> "12.3M（12,345,678）"，842 -> "842"。
 */
export function formatTokensWithExact(n?: number | null): string {
  const v = normalizeTokenCount(n)
  if (v < 1_000) return String(v)
  return `${formatTokens(v)}（${formatTokensExact(v)}）`
}
