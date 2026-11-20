<script lang="ts" setup>
import { computed, ref } from 'vue'
import MarkdownIt from 'markdown-it'
import mdKatex from '@traptitech/markdown-it-katex'
import mila from 'markdown-it-link-attributes'
import hljs from 'highlight.js'
import { useBasicLayout } from '@/hooks/useBasicLayout'
import { t } from '@/locales'

interface Props {
  inversion?: boolean
  error?: boolean
  text?: string
  loading?: boolean
  asRawText?: boolean
}

const props = defineProps<Props>()

const { isMobile } = useBasicLayout()

const textRef = ref<HTMLElement>()

const mdi = new MarkdownIt({
  linkify: true,
  highlight(code, language) {
    const validLang = !!(language && hljs.getLanguage(language))
    if (validLang) {
      const lang = language ?? ''
      return highlightBlock(hljs.highlight(code, { language: lang }).value, lang)
    }
    return highlightBlock(hljs.highlightAuto(code).value, '')
  },
})

mdi.use(mila, { attrs: { target: '_blank', rel: 'noopener' } })
mdi.use(mdKatex, { blockClass: 'katexmath-block rounded-md p-[10px]', errorColor: ' #cc0000' })

const wrapClass = computed(() => {
  return [
    'min-w-[20px]',
    'break-words',
    props.inversion
      ? [
          'max-w-[70%]',
          'rounded-xl',
          'bg-sky-100',
          'px-4',
          isMobile.value ? 'py-2' : 'py-3',
          'text-slate-800',
          'dark:bg-slate-800',
          'dark:text-slate-100',
          'message-request',
        ]
      : ['w-full', 'max-w-none', 'bg-transparent', 'p-0', 'text-[15px]', 'text-slate-800', 'dark:text-slate-100', 'message-reply'],
    { 'text-red-500': props.error },
  ]
})

const text = computed(() => {
  const value = props.text ?? ''
  if (!props.asRawText)
    return mdi.render(value)
  return value
})

function highlightBlock(str: string, lang?: string) {
  return `<pre class="code-block-wrapper"><div class="code-block-header"><span class="code-block-header__lang">${lang}</span><span class="code-block-header__copy">${t('chat.copyCode')}</span></div><code class="hljs code-block-body ${lang}">${str}</code></pre>`
}

defineExpose({ textRef })
</script>

<template>
  <div :class="wrapClass">
    <template v-if="loading && !text.trim()">
      <div class="flex items-center gap-2 py-1 text-sm text-slate-400 dark:text-slate-500" role="status" aria-live="polite">
        <span class="h-1.5 w-1.5 rounded-full bg-slate-400 animate-pulse" />
        <span>思考中...</span>
      </div>
    </template>
    <template v-else>
      <div ref="textRef" class="break-words" :class="[inversion ? 'leading-6' : 'leading-7']">
        <div v-if="!inversion">
          <div v-if="!asRawText" class="markdown-body" v-html="text" />
          <div v-else class="whitespace-pre-wrap" v-text="text" />
        </div>
        <div v-else class="whitespace-pre-wrap" v-text="text" />
      </div>
    </template>
  </div>
</template>

<style lang="less">
@import url(./style.less);
</style>
