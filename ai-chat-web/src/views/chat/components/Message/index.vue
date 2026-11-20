<script setup lang='ts'>
import { computed, ref } from 'vue'
import { NDropdown } from 'naive-ui'
import TextComponent from './Text.vue'
import { SvgIcon } from '@/components/common'
import { copyText } from '@/utils/format'
import { useIconRender } from '@/hooks/useIconRender'
import { t } from '@/locales'
import { useBasicLayout } from '@/hooks/useBasicLayout'

interface Props {
  dateTime?: string
  text?: string
  inversion?: boolean
  error?: boolean
  loading?: boolean
  source?: 'cache' | 'llm' | 'system' | 'stopped'
  showTime?: boolean
}

interface Emit {
  (ev: 'regenerate'): void
  (ev: 'delete'): void
}

const props = defineProps<Props>()

const emit = defineEmits<Emit>()

const { isMobile } = useBasicLayout()

const { iconRender } = useIconRender()

const textRef = ref<HTMLElement>()

const asRawText = ref(props.inversion)

const messageRef = ref<HTMLElement>()

const sourceLabel = computed(() => {
  if (props.source === 'cache')
    return '缓存命中'
  if (props.source === 'llm')
    return '大模型回答'
  if (props.source === 'system')
    return '系统回复'
  if (props.source === 'stopped')
    return '已停止工作'
  return ''
})

const sourceIcon = computed(() => {
  if (props.source === 'cache')
    return 'ri:database-2-line'
  if (props.source === 'llm')
    return 'ri:cpu-line'
  if (props.source === 'stopped')
    return 'ri:stop-circle-line'
  return 'ri:information-line'
})

const sourceClass = computed(() => {
  if (props.source === 'stopped')
    return 'text-red-600 dark:text-red-400'
  return 'text-slate-400 dark:text-slate-500'
})

const options = computed(() => {
  const common = [
    {
      label: t('chat.copy'),
      key: 'copyText',
      icon: iconRender({ icon: 'ri:file-copy-2-line' }),
    },
    {
      label: t('common.delete'),
      key: 'delete',
      icon: iconRender({ icon: 'ri:delete-bin-line' }),
    },
  ]

  if (!props.inversion) {
    common.unshift({
      label: asRawText.value ? t('chat.preview') : t('chat.showRawText'),
      key: 'toggleRenderType',
      icon: iconRender({ icon: asRawText.value ? 'ic:outline-code-off' : 'ic:outline-code' }),
    })
  }

  return common
})

function handleSelect(key: 'copyText' | 'delete' | 'toggleRenderType') {
  switch (key) {
    case 'copyText':
      copyText({ text: props.text ?? '' })
      return
    case 'toggleRenderType':
      asRawText.value = !asRawText.value
      return
    case 'delete':
      emit('delete')
  }
}

function handleRegenerate() {
  messageRef.value?.scrollIntoView()
  emit('regenerate')
}
</script>

<template>
  <div
    ref="messageRef"
    class="group flex w-full"
    :class="[inversion ? 'mb-6 justify-end' : 'mb-12 last:mb-0 justify-start']"
  >
    <div
      class="flex w-full flex-col"
      :class="[inversion ? 'items-end' : 'items-start']"
    >
      <time
        v-if="showTime"
        class="mb-2 text-[11px] font-medium tabular-nums tracking-[0.01em] text-slate-400 dark:text-slate-500"
        :class="[inversion ? 'text-right' : 'text-left']"
      >
        {{ dateTime }}
      </time>
      <div
        class="flex w-full flex-col"
        :class="[inversion ? 'items-end' : 'items-start']"
      >
        <TextComponent
          ref="textRef"
          :inversion="inversion"
          :error="error"
          :text="text"
          :loading="loading"
          :as-raw-text="asRawText"
        />
        <div v-if="!inversion" class="mt-4 flex w-full max-w-none items-center border-t border-sky-100 pt-3 dark:border-slate-800">
          <span v-if="sourceLabel && !loading" class="inline-flex items-center gap-1.5 text-xs" :class="sourceClass">
            <SvgIcon :icon="sourceIcon" class="text-sm" />
            {{ sourceLabel }}
          </span>
          <div class="ml-auto flex items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100">
            <button
              class="inline-flex h-7 w-7 items-center justify-center rounded-md text-slate-400 transition hover:bg-sky-50 hover:text-slate-700 focus:outline-none focus:ring-2 focus:ring-sky-300 dark:text-slate-500 dark:hover:bg-slate-800 dark:hover:text-slate-200"
              title="重新生成"
              aria-label="重新生成"
              @click="handleRegenerate"
            >
              <SvgIcon icon="ri:restart-line" />
            </button>
            <NDropdown
              :trigger="isMobile ? 'click' : 'hover'"
              placement="right"
              :options="options"
              @select="handleSelect"
            >
              <button
                class="inline-flex h-7 w-7 items-center justify-center rounded-md text-slate-400 transition hover:bg-sky-50 hover:text-slate-700 focus:outline-none focus:ring-2 focus:ring-sky-300 dark:text-slate-500 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                title="更多操作"
                aria-label="更多操作"
              >
                <SvgIcon icon="ri:more-2-fill" />
              </button>
            </NDropdown>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
