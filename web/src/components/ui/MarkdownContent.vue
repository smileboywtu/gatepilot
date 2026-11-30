<script setup lang="ts">
import { computed } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'

const props = defineProps<{
  content: string
}>()

marked.setOptions({
  gfm: true,
  breaks: true,
})

const renderedHtml = computed(() => {
  const raw = (props.content || '').trim()
  if (!raw) return ''
  const html = marked.parse(raw, { async: false }) as string
  return DOMPurify.sanitize(html, {
    USE_PROFILES: { html: true },
  })
})
</script>

<template>
  <div class="gp-markdown" v-html="renderedHtml" />
</template>

<style scoped>
.gp-markdown {
  font-size: 0.75rem;
  line-height: 1.65;
  color: #e2e8f0;
  word-break: break-word;
}

.gp-markdown :deep(> *:first-child) {
  margin-top: 0;
}

.gp-markdown :deep(> *:last-child) {
  margin-bottom: 0;
}

.gp-markdown :deep(h1),
.gp-markdown :deep(h2),
.gp-markdown :deep(h3),
.gp-markdown :deep(h4) {
  font-weight: 600;
  color: #f8fafc;
  margin-top: 0.85em;
  margin-bottom: 0.4em;
  line-height: 1.35;
}

.gp-markdown :deep(h1) {
  font-size: 0.95rem;
  border-bottom: 1px solid #1e293b;
  padding-bottom: 0.25rem;
}

.gp-markdown :deep(h2) {
  font-size: 0.875rem;
  color: #67e8f9;
}

.gp-markdown :deep(h3),
.gp-markdown :deep(h4) {
  font-size: 0.8rem;
  color: #cbd5e1;
}

.gp-markdown :deep(p) {
  margin: 0.45em 0;
}

.gp-markdown :deep(strong) {
  color: #f8fafc;
  font-weight: 600;
}

.gp-markdown :deep(ul),
.gp-markdown :deep(ol) {
  margin: 0.45em 0;
  padding-left: 1.25rem;
}

.gp-markdown :deep(ul) {
  list-style-type: disc;
}

.gp-markdown :deep(ol) {
  list-style-type: decimal;
}

.gp-markdown :deep(li) {
  margin: 0.22em 0;
}

.gp-markdown :deep(li::marker) {
  color: #38bdf8;
}

.gp-markdown :deep(blockquote) {
  margin: 0.55em 0;
  padding: 0.35rem 0.75rem;
  border-left: 3px solid #06b6d4;
  background: rgba(6, 182, 212, 0.08);
  border-radius: 0 0.5rem 0.5rem 0;
  color: #cbd5e1;
}

.gp-markdown :deep(code) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.72rem;
  background: rgba(15, 23, 42, 0.9);
  border: 1px solid rgba(51, 65, 85, 0.75);
  color: #67e8f9;
  padding: 0.1rem 0.32rem;
  border-radius: 0.3rem;
}

.gp-markdown :deep(pre) {
  margin: 0.55em 0;
  padding: 0.65rem 0.8rem;
  background: #020617;
  border: 1px solid #1e293b;
  border-radius: 0.6rem;
  overflow-x: auto;
}

.gp-markdown :deep(pre code) {
  background: transparent;
  border: none;
  padding: 0;
  color: #e2e8f0;
  font-size: 0.71rem;
  line-height: 1.55;
}

.gp-markdown :deep(table) {
  width: 100%;
  border-collapse: collapse;
  margin: 0.6em 0;
  font-size: 0.72rem;
  overflow: hidden;
  border-radius: 0.5rem;
  border: 1px solid #1e293b;
}

.gp-markdown :deep(thead) {
  background: rgba(15, 23, 42, 0.9);
}

.gp-markdown :deep(th),
.gp-markdown :deep(td) {
  border: 1px solid #1e293b;
  padding: 0.35rem 0.55rem;
  text-align: left;
}

.gp-markdown :deep(th) {
  color: #94a3b8;
  font-weight: 600;
}

.gp-markdown :deep(hr) {
  border: none;
  border-top: 1px solid #1e293b;
  margin: 0.75em 0;
}

.gp-markdown :deep(a) {
  color: #38bdf8;
  text-decoration: underline;
  text-underline-offset: 2px;
}
</style>
