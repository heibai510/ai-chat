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
  source?: 'cache' | 'llm' | 'system'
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
  return ''
})

const sourceClass = computed(() => {
  if (props.source === 'cache')
    return 'border border-emerald-200 bg-emerald-50 text-emerald-700'
  if (props.source === 'llm')
    return 'border border-sky-200 bg-sky-50 text-sky-700'
  return 'border border-slate-200 bg-slate-50 text-slate-600'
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
    class="flex w-full mb-8"
    :class="[inversion ? 'justify-end' : 'justify-start']"
  >
    <div
      class="flex w-full flex-col"
      :class="[inversion ? 'items-end' : 'items-start']"
    >
      <time
        v-if="showTime"
        class="mb-3 text-xs tabular-nums text-slate-400"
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
        <div class="mt-3 flex items-center gap-1.5">
          <span
            v-if="!inversion && sourceLabel"
            class="inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium"
            :class="sourceClass"
          >
            {{ sourceLabel }}
          </span>
          <button
            v-if="!inversion"
            class="inline-flex h-8 w-8 items-center justify-center rounded-full text-slate-400 transition hover:bg-slate-100 hover:text-slate-700 focus:outline-none focus:ring-2 focus:ring-sky-300"
            title="重新生成"
            aria-label="重新生成"
            @click="handleRegenerate"
          >
            <SvgIcon icon="ri:restart-line" />
          </button>
          <NDropdown
            :trigger="isMobile ? 'click' : 'hover'"
            :placement="inversion ? 'left' : 'right'"
            :options="options"
            @select="handleSelect"
          >
            <button
              class="inline-flex h-8 w-8 items-center justify-center rounded-full text-slate-400 transition hover:bg-slate-100 hover:text-slate-700 focus:outline-none focus:ring-2 focus:ring-sky-300"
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
</template>
