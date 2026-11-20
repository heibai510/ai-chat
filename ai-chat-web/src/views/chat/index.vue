<script setup lang='ts'>
import type { Ref } from 'vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { storeToRefs } from 'pinia'
import { NAutoComplete, NButton, NInput, useDialog, useMessage } from 'naive-ui'
import html2canvas from 'html2canvas'
import { Message } from './components'
import { useScroll } from './hooks/useScroll'
import { useChat } from './hooks/useChat'
import { useCopyCode } from './hooks/useCopyCode'
import { useUsingContext } from './hooks/useUsingContext'
import HeaderComponent from './components/Header/index.vue'
import { HoverButton, SvgIcon } from '@/components/common'
import { useBasicLayout } from '@/hooks/useBasicLayout'
import { useChatStore, usePromptStore } from '@/store'
import { fetchChatAPIProcess } from '@/api'
import { t } from '@/locales'

let controller = new AbortController()

const openLongReply = import.meta.env.VITE_GLOB_OPEN_LONG_REPLY === 'true'

const route = useRoute()
const dialog = useDialog()
const ms = useMessage()

const chatStore = useChatStore()

useCopyCode()

const { isMobile } = useBasicLayout()
const { addChat, updateChat, updateChatSome, getChatByUuidAndIndex } = useChat()
const { scrollRef, scrollToBottom, scrollToBottomIfAtBottom } = useScroll()
const { usingContext } = useUsingContext()

const { uuid } = route.params as { uuid: string }

const dataSources = computed(() => chatStore.getChatByUuid(+uuid))
const conversationList = computed(() => dataSources.value.filter(item => (!item.inversion && !item.error)))
const sessionTokenStats = computed(() => {
  return dataSources.value.reduce(
    (stats, item) => {
      if (item.source === 'cache')
        stats.saved += Math.max(0, item.savedTokens ?? 0)
      if (item.source === 'llm')
        stats.consumed += Math.max(0, item.totalTokens ?? 0)
      return stats
    },
    { saved: 0, consumed: 0 },
  )
})

const prompt = ref<string>('')
const loading = ref<boolean>(false)
const activeResponseIndex = ref<number | null>(null)
const inputRef = ref<Ref | null>(null)

// 添加PromptStore
const promptStore = usePromptStore()

// 使用storeToRefs，保证store修改后，联想部分能够重新渲染
const { promptList: promptTemplate } = storeToRefs<any>(promptStore)

// 未知原因刷新页面，loading 状态不会重置，手动重置
dataSources.value.forEach((item, index) => {
  if (item.loading)
    updateChatSome(+uuid, index, { loading: false })
})

function formatToken(value: number) {
  if (value >= 1_000_000)
    return (value / 1_000_000).toFixed(1) + 'M'
  if (value >= 1_000)
    return (value / 1_000).toFixed(1) + 'K'
  return String(value)
}

function handleSubmit() {
  onConversation()
}

async function onConversation() {
  let message = prompt.value

  if (loading.value)
    return

  if (!message || message.trim() === '')
    return

  controller = new AbortController()

  addChat(
    +uuid,
    {
      dateTime: new Date().toLocaleString(),
      text: message,
      inversion: true,
      error: false,
      conversationOptions: null,
      requestOptions: { prompt: message, options: null },
    },
  )
  scrollToBottom()

  loading.value = true
  prompt.value = ''

  let options: Chat.ConversationRequest = {}
  const lastContext = conversationList.value[conversationList.value.length - 1]?.conversationOptions

  if (lastContext && usingContext.value)
    options = { ...lastContext }

  addChat(
    +uuid,
    {
      dateTime: new Date().toLocaleString(),
      text: '',
      loading: true,
      inversion: false,
      error: false,
      conversationOptions: null,
      requestOptions: { prompt: message, options: { ...options } },
    },
  )
  activeResponseIndex.value = dataSources.value.length - 1
  scrollToBottom()

  try {
    let lastText = ''
    const fetchChatAPIOnce = async () => {
      await fetchChatAPIProcess<Chat.ConversationResponse>({
        prompt: message,
        options,
        signal: controller.signal,
        onDownloadProgress: ({ event }) => {
          const xhr = event.target
          const { responseText } = xhr
          // Always process the final line
          const lastIndex = responseText.lastIndexOf('\n', responseText.length - 2)
          let chunk = responseText
          if (lastIndex !== -1)
            chunk = responseText.substring(lastIndex)
          try {
            const data = JSON.parse(chunk)
            updateChat(
              +uuid,
              dataSources.value.length - 1,
              {
                dateTime: new Date().toLocaleString(),
                text: lastText + (data.text ?? ''),
                inversion: false,
                error: false,
                loading: true,
                source: data.source,
                savedTokens: data.savedTokens,
                totalTokens: data.totalTokens,
                conversationOptions: { conversationId: data.conversationId, parentMessageId: data.id },
                requestOptions: { prompt: message, options: { ...options } },
              },
            )

            if (!data.usageFinal && openLongReply && data.detail.choices[0].finish_reason === 'length') {
              options.parentMessageId = data.id
              lastText = data.text
              message = ''
              return fetchChatAPIOnce()
            }

            scrollToBottomIfAtBottom()
          }
          catch (error) {
          //
          }
        },
      })
    }

    await fetchChatAPIOnce()
  }
  catch (error: any) {
    const errorMessage = error?.message ?? t('common.wrong')

    if (error.message === 'canceled') {
      updateChatSome(
        +uuid,
        dataSources.value.length - 1,
        {
          loading: false,
        },
      )
      scrollToBottomIfAtBottom()
      return
    }

    const currentChat = getChatByUuidAndIndex(+uuid, dataSources.value.length - 1)

    if (currentChat?.text && currentChat.text !== '') {
      updateChatSome(
        +uuid,
        dataSources.value.length - 1,
        {
          text: `${currentChat.text}\n[${errorMessage}]`,
          error: false,
          loading: false,
        },
      )
      return
    }

    updateChat(
      +uuid,
      dataSources.value.length - 1,
      {
        dateTime: new Date().toLocaleString(),
        text: errorMessage,
        inversion: false,
        error: true,
        loading: false,
        conversationOptions: null,
        requestOptions: { prompt: message, options: { ...options } },
      },
    )
    scrollToBottomIfAtBottom()
  }
  finally {
    updateChatSome(+uuid, dataSources.value.length - 1, { loading: false })
    activeResponseIndex.value = null
    loading.value = false
  }
}

async function onRegenerate(index: number) {
  if (loading.value)
    return

  controller = new AbortController()

  const { requestOptions } = dataSources.value[index]

  let message = requestOptions?.prompt ?? ''

  let options: Chat.ConversationRequest = {}

  if (requestOptions.options)
    options = { ...requestOptions.options }

  loading.value = true
  activeResponseIndex.value = index

  updateChat(
    +uuid,
    index,
    {
      dateTime: new Date().toLocaleString(),
      text: '',
      inversion: false,
      error: false,
      loading: true,
      conversationOptions: null,
      requestOptions: { prompt: message, ...options },
    },
  )

  try {
    let lastText = ''
    const fetchChatAPIOnce = async () => {
      await fetchChatAPIProcess<Chat.ConversationResponse>({
        prompt: message,
        options,
        signal: controller.signal,
        onDownloadProgress: ({ event }) => {
          const xhr = event.target
          const { responseText } = xhr
          // Always process the final line
          const lastIndex = responseText.lastIndexOf('\n', responseText.length - 2)
          let chunk = responseText
          if (lastIndex !== -1)
            chunk = responseText.substring(lastIndex)
          try {
            const data = JSON.parse(chunk)
            updateChat(
              +uuid,
              index,
              {
                dateTime: new Date().toLocaleString(),
                text: lastText + (data.text ?? ''),
                inversion: false,
                error: false,
                loading: true,
                source: data.source,
                savedTokens: data.savedTokens,
                totalTokens: data.totalTokens,
                conversationOptions: { conversationId: data.conversationId, parentMessageId: data.id },
                requestOptions: { prompt: message, ...options },
              },
            )

            if (openLongReply && data.detail.choices[0].finish_reason === 'length') {
              options.parentMessageId = data.id
              lastText = data.text
              message = ''
              return fetchChatAPIOnce()
            }
          }
          catch (error) {
            //
          }
        },
      })
    }
    await fetchChatAPIOnce()
  }
  catch (error: any) {
    if (error.message === 'canceled') {
      updateChatSome(
        +uuid,
        index,
        {
          loading: false,
        },
      )
      return
    }

    const errorMessage = error?.message ?? t('common.wrong')

    updateChat(
      +uuid,
      index,
      {
        dateTime: new Date().toLocaleString(),
        text: errorMessage,
        inversion: false,
        error: true,
        loading: false,
        conversationOptions: null,
        requestOptions: { prompt: message, ...options },
      },
    )
  }
  finally {
    updateChatSome(+uuid, index, { loading: false })
    activeResponseIndex.value = null
    loading.value = false
  }
}

function handleExport() {
  if (loading.value)
    return

  const d = dialog.warning({
    title: t('chat.exportImage'),
    content: t('chat.exportImageConfirm'),
    positiveText: t('common.yes'),
    negativeText: t('common.no'),
    onPositiveClick: async () => {
      try {
        d.loading = true
        const ele = document.getElementById('image-wrapper')
        const canvas = await html2canvas(ele as HTMLDivElement, {
          useCORS: true,
        })
        const imgUrl = canvas.toDataURL('image/png')
        const tempLink = document.createElement('a')
        tempLink.style.display = 'none'
        tempLink.href = imgUrl
        tempLink.setAttribute('download', 'chat-shot.png')
        if (typeof tempLink.download === 'undefined')
          tempLink.setAttribute('target', '_blank')

        document.body.appendChild(tempLink)
        tempLink.click()
        document.body.removeChild(tempLink)
        window.URL.revokeObjectURL(imgUrl)
        d.loading = false
        ms.success(t('chat.exportSuccess'))
        Promise.resolve()
      }
      catch (error: any) {
        ms.error(t('chat.exportFailed'))
      }
      finally {
        d.loading = false
      }
    },
  })
}

function handleDelete(index: number) {
  if (loading.value)
    return

  dialog.warning({
    title: t('chat.deleteMessage'),
    content: t('chat.deleteMessageConfirm'),
    positiveText: t('common.yes'),
    negativeText: t('common.no'),
    onPositiveClick: () => {
      chatStore.deleteChatByUuid(+uuid, index)
    },
  })
}

function handleClear() {
  if (loading.value)
    return

  dialog.warning({
    title: t('chat.clearChat'),
    content: t('chat.clearChatConfirm'),
    positiveText: t('common.yes'),
    negativeText: t('common.no'),
    onPositiveClick: () => {
      chatStore.clearChatByUuid(+uuid)
    },
  })
}

function handleEnter(event: KeyboardEvent) {
  if (!isMobile.value) {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault()
      handleSubmit()
    }
  }
  else {
    if (event.key === 'Enter' && event.ctrlKey) {
      event.preventDefault()
      handleSubmit()
    }
  }
}

function handleStop() {
  if (loading.value) {
    if (activeResponseIndex.value !== null) {
      updateChatSome(+uuid, activeResponseIndex.value, {
        loading: false,
        source: 'stopped',
      })
    }
    controller.abort()
    loading.value = false
  }
}

// 可优化部分
// 搜索选项计算，这里使用value作为索引项，所以当出现重复value时渲染异常(多项同时出现选中效果)
// 理想状态下其实应该是key作为索引项,但官方的renderOption会出现问题，所以就需要value反renderLabel实现
const searchOptions = computed(() => {
  if (prompt.value.startsWith('/')) {
    return promptTemplate.value.filter((item: { key: string }) => item.key.toLowerCase().includes(prompt.value.substring(1).toLowerCase())).map((obj: { value: any }) => {
      return {
        label: obj.value,
        value: obj.value,
      }
    })
  }
  else {
    return []
  }
})

// value反渲染key
const renderOption = (option: { label: string }) => {
  for (const i of promptTemplate.value) {
    if (i.value === option.label)
      return [i.key]
  }
  return []
}

const placeholder = computed(() => {
  if (isMobile.value)
    return t('chat.placeholderMobile')
  return t('chat.placeholder')
})

const buttonDisabled = computed(() => {
  return loading.value || !prompt.value || prompt.value.trim() === ''
})

const footerClass = computed(() => {
  let classes = ['p-4']
  if (isMobile.value)
    classes = ['sticky', 'left-0', 'bottom-0', 'right-0', 'p-2', 'pr-3', 'overflow-hidden']
  return classes
})

onMounted(() => {
  scrollToBottom()
  if (inputRef.value && !isMobile.value)
    inputRef.value?.focus()
})

onUnmounted(() => {
  if (loading.value)
    controller.abort()
})
</script>

<template>
  <div class="flex h-full w-full bg-white text-slate-900 dark:bg-slate-950 dark:text-slate-100">
    <aside
      v-if="!isMobile"
      class="flex w-[220px] shrink-0 flex-col border-r border-sky-100 bg-sky-50 dark:border-slate-800 dark:bg-slate-900"
      aria-label="会话统计与工具"
    >
      <section class="px-5 py-6">
        <h2 class="text-sm font-semibold text-slate-700 dark:text-slate-200">
          本次会话
        </h2>
        <dl class="mt-6 space-y-6">
          <div>
            <dt class="flex items-center gap-2 text-xs text-slate-500 dark:text-slate-400">
              <SvgIcon icon="ri:database-2-line" class="text-sm" />
              缓存节省
            </dt>
            <dd class="mt-2 text-2xl font-semibold tabular-nums tracking-tight text-slate-900 dark:text-slate-100">
              {{ formatToken(sessionTokenStats.saved) }}
              <span class="ml-1 text-xs font-medium tracking-normal text-slate-400 dark:text-slate-500">Tokens</span>
            </dd>
          </div>
          <div>
            <dt class="flex items-center gap-2 text-xs text-slate-500 dark:text-slate-400">
              <SvgIcon icon="ri:cpu-line" class="text-sm" />
              大模型消耗
            </dt>
            <dd class="mt-2 text-2xl font-semibold tabular-nums tracking-tight text-slate-900 dark:text-slate-100">
              {{ formatToken(sessionTokenStats.consumed) }}
              <span class="ml-1 text-xs font-medium tracking-normal text-slate-400 dark:text-slate-500">Tokens</span>
            </dd>
          </div>
        </dl>
      </section>
      <div class="mt-auto flex items-center gap-1 border-t border-sky-100 px-4 py-4 dark:border-slate-800">
        <button
          class="inline-flex h-9 w-9 items-center justify-center rounded-md text-slate-500 transition hover:bg-sky-100 hover:text-slate-900 focus:outline-none focus:ring-2 focus:ring-sky-300 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
          title="清空当前会话"
          aria-label="清空当前会话"
          @click="handleClear"
        >
          <SvgIcon icon="ri:delete-bin-line" />
        </button>
        <button
          class="inline-flex h-9 w-9 items-center justify-center rounded-md text-slate-500 transition hover:bg-sky-100 hover:text-slate-900 focus:outline-none focus:ring-2 focus:ring-sky-300 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
          title="下载当前对话"
          aria-label="下载当前对话"
          @click="handleExport"
        >
          <SvgIcon icon="ri:download-2-line" />
        </button>
      </div>
    </aside>
    <div class="flex min-w-0 flex-1 flex-col bg-white dark:bg-slate-950">
      <HeaderComponent
        v-if="isMobile"
        @export="handleExport"
      />
    <main class="min-w-0 flex-1 overflow-hidden bg-white dark:bg-slate-950">
      <div
        id="scrollRef"
        ref="scrollRef"
        class="h-full overflow-hidden overflow-y-auto"
      >
        <div
          id="image-wrapper"
          class="mx-auto w-full bg-white dark:bg-slate-950"
          :class="[isMobile ? 'max-w-4xl p-4' : 'max-w-[52rem] px-10 pt-12 pb-[17px]']"
        >
          <template v-if="!dataSources.length">
            <div class="flex min-h-[calc(100vh-12rem)] flex-col items-center justify-center text-center">
              <SvgIcon icon="ri:bubble-chart-fill" class="text-4xl text-sky-300 dark:text-sky-500" />
              <p class="mt-4 text-base font-medium text-slate-600 dark:text-slate-300">
                今天想做些什么
              </p>
            </div>
          </template>
          <template v-else>
            <div class="pb-[17px]">
              <Message
                v-for="(item, index) of dataSources"
                :key="index"
                :show-time="index === 0 || item.inversion"
                :date-time="item.dateTime"
                :text="item.text"
                :inversion="item.inversion"
                :error="item.error"
                :loading="item.loading"
                :source="item.source"
                @regenerate="onRegenerate(index)"
                @delete="handleDelete(index)"
              />
            </div>
          </template>
        </div>
      </div>
    </main>
    <footer class="bg-white dark:bg-slate-900" :class="footerClass">
      <div class="mx-auto w-full max-w-[52rem]">
        <div class="flex items-end gap-2">
          <template v-if="isMobile">
            <HoverButton @click="handleClear">
              <span class="text-xl text-slate-500 dark:text-slate-300">
                <SvgIcon icon="ri:delete-bin-line" />
              </span>
            </HoverButton>
            <HoverButton @click="handleExport">
              <span class="text-xl text-slate-500 dark:text-slate-300">
                <SvgIcon icon="ri:download-2-line" />
              </span>
            </HoverButton>
          </template>
          <div class="relative flex-1">
            <NAutoComplete class="chat-input" v-model:value="prompt" :options="searchOptions" :render-label="renderOption">
              <template #default="{ handleInput, handleBlur, handleFocus }">
                <NInput
                  ref="inputRef"
                  v-model:value="prompt"
                  type="textarea"
                  :placeholder="placeholder"
                  :autosize="{ minRows: 3, maxRows: isMobile ? 6 : 8 }"
                  :input-props="{ style: { paddingRight: '4.25rem', paddingBottom: '2.75rem' } }"
                  @input="handleInput"
                  @focus="handleFocus"
                  @blur="handleBlur"
                  @keypress="handleEnter"
                />
              </template>
            </NAutoComplete>
            <NButton
              :type="loading ? 'error' : 'primary'"
              :disabled="loading ? false : buttonDisabled"
              :title="loading ? '停止回答' : '发送消息'"
              :aria-label="loading ? '停止回答' : '发送消息'"
              :class="['composer-send-button', !loading && 'send-button']"
              @click="loading ? handleStop() : handleSubmit()"
            >
              <template #icon>
                <SvgIcon :icon="loading ? 'ri:stop-fill' : 'ri:send-plane-fill'" />
              </template>
            </NButton>
          </div>
        </div>
      </div>
    </footer>
    </div>
  </div>
</template>

<style scoped>
.chat-input :deep(.n-input) {
  border-color: #dbeafe;
  border-radius: 1.25rem;
  background-color: #fff;
  box-shadow: none;
}

:deep(.composer-send-button) {
  position: absolute;
  right: 0.75rem;
  bottom: 0.75rem;
  z-index: 1;
  width: 2.5rem;
  min-width: 2.5rem;
  height: 2.5rem;
  border-radius: 0.75rem;
}

.chat-input :deep(.n-input.n-input--focus) {
  border-color: #7aa2e8;
  box-shadow: 0 0 0 2px rgba(122, 162, 232, 0.16);
}

:deep(.send-button) {
  border-color: #5f87d1 !important;
  background-color: #5f87d1 !important;
}

:deep(.send-button:hover) {
  border-color: #4b73bc !important;
  background-color: #4b73bc !important;
}

.dark .chat-input :deep(.n-input) {
  border-color: #475569;
  background-color: #29313d;
}

.dark .chat-input :deep(.n-input.n-input--focus) {
  border-color: #5b83c9;
  box-shadow: 0 0 0 2px rgba(91, 131, 201, 0.2);
}
</style>
