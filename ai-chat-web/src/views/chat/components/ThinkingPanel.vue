<script setup lang="ts">
import { nextTick, onUnmounted, ref, watch } from 'vue'
import { SvgIcon } from '@/components/common'

const props = defineProps<{ text: string; active: boolean; stopped: boolean }>()
const expanded = ref(props.active)
const box = ref<HTMLDivElement>()
const seconds = ref(0)
let timer: ReturnType<typeof setInterval> | undefined

watch(() => props.active, (active) => {
  expanded.value = active
  clearInterval(timer)
  if (active) {
    const start = performance.now()
    seconds.value = 0
    timer = setInterval(() => { seconds.value = (performance.now() - start) / 1000 }, 100)
  }
}, { immediate: true })

watch(() => props.text, async () => {
  const el = box.value
  if (!expanded.value || !el || el.scrollHeight - el.scrollTop - el.clientHeight > 40)
    return
  await nextTick()
  el.scrollTop = el.scrollHeight
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="mb-4 text-sm text-slate-500 dark:text-slate-400" data-html2canvas-ignore>
    <button type="button" class="flex items-center gap-2 py-1 hover:text-sky-600" :aria-expanded="expanded" @click="expanded = !expanded">
      <SvgIcon icon="ri:lightbulb-line" :class="{ 'animate-pulse': active }" />
      {{ active ? '深度思考中' : stopped ? '思考已停止' : '已深度思考' }}
      <span class="tabular-nums">{{ seconds.toFixed(1) }} 秒</span>
      <SvgIcon :icon="expanded ? 'ri:arrow-up-s-line' : 'ri:arrow-down-s-line'" />
    </button>
    <div v-show="expanded" ref="box" class="mt-2 max-h-64 overflow-y-auto whitespace-pre-wrap break-words border-l-2 border-sky-200 pl-4 leading-6 dark:border-slate-600" v-text="text" />
  </section>
</template>
