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
  font-size: 0.8125rem;
  line-height: 1.7;
  color: var(--gp-ink-secondary, #3f3f46);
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
  color: var(--gp-ink, #09090b);
  margin-top: 0.9em;
  margin-bottom: 0.4em;
  line-height: 1.4;
}

.gp-markdown :deep(h1) {
  font-size: 1rem;
  border-bottom: 1px solid var(--gp-border, #e4e4e7);
  padding-bottom: 0.25rem;
}

.gp-markdown :deep(h2) {
  font-size: 0.9rem;
  color: var(--gp-ink, #09090b);
}

.gp-markdown :deep(h3),
.gp-markdown :deep(h4) {
  font-size: 0.85rem;
  color: var(--gp-ink, #09090b);
}

.gp-markdown :deep(p) {
  margin: 0.45em 0;
}

.gp-markdown :deep(strong) {
  color: var(--gp-ink, #09090b);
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
  color: var(--gp-ink-muted, #52525b);
}

.gp-markdown :deep(blockquote) {
  margin: 0.55em 0;
  padding: 0.4rem 0.75rem;
  border-left: 3px solid var(--gp-border-strong, #d4d4d8);
  background: var(--gp-surface-subtle, #f4f4f5);
  border-radius: 0 0.5rem 0.5rem 0;
  color: var(--gp-ink-secondary, #3f3f46);
}

.gp-markdown :deep(code) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  background: var(--gp-surface-subtle, #f4f4f5);
  border: 1px solid var(--gp-border, #e4e4e7);
  color: var(--gp-ink, #09090b);
  padding: 0.1rem 0.32rem;
  border-radius: 0.3rem;
}

.gp-markdown :deep(pre) {
  margin: 0.55em 0;
  padding: 0.7rem 0.85rem;
  background: var(--gp-surface-subtle, #f4f4f5);
  border: 1px solid var(--gp-border, #e4e4e7);
  border-radius: 0.6rem;
  overflow-x: auto;
}

.gp-markdown :deep(pre code) {
  background: transparent;
  border: none;
  padding: 0;
  color: var(--gp-ink, #09090b);
  font-size: 0.75rem;
  line-height: 1.6;
}

.gp-markdown :deep(table) {
  width: 100%;
  border-collapse: collapse;
  margin: 0.6em 0;
  font-size: 0.75rem;
  overflow: hidden;
  border-radius: 0.5rem;
  border: 1px solid var(--gp-border, #e4e4e7);
}

.gp-markdown :deep(thead) {
  background: var(--gp-table-head, #f4f4f5);
}

.gp-markdown :deep(th),
.gp-markdown :deep(td) {
  border: 1px solid var(--gp-border, #e4e4e7);
  padding: 0.4rem 0.6rem;
  text-align: left;
}

.gp-markdown :deep(th) {
  color: var(--gp-ink-secondary, #3f3f46);
  font-weight: 600;
}

.gp-markdown :deep(hr) {
  border: none;
  border-top: 1px solid var(--gp-border, #e4e4e7);
  margin: 0.75em 0;
}

.gp-markdown :deep(a) {
  color: var(--gp-ink, #09090b);
  text-decoration: underline;
  text-underline-offset: 2px;
}
</style>
