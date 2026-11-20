<script setup lang='ts'>
import { computed, ref } from 'vue'
import { NModal, NTabPane, NTabs } from 'naive-ui'
import General from './General.vue'
import Advanced from './Advanced.vue'
import About from './About.vue'
import { useAuthStore } from '@/store'
import { SvgIcon } from '@/components/common'

interface Props {
  visible: boolean
}

interface Emit {
  (e: 'update:visible', visible: boolean): void
}

const props = defineProps<Props>()

const emit = defineEmits<Emit>()

const authStore = useAuthStore()

const isChatGPTAPI = computed<boolean>(() => !!authStore.isChatGPTAPI)

const active = ref('General')

const show = computed({
  get() {
    return props.visible
  },
  set(visible: boolean) {
    emit('update:visible', visible)
  },
})
</script>

<template>
  <NModal
    v-model:show="show"
    :auto-focus="false"
    preset="card"
    style="width: min(720px, calc(100vw - 32px)); max-height: min(760px, calc(100vh - 32px))"
  >
    <NTabs v-model:value="active" type="line" animated>
      <NTabPane name="General" tab="General">
        <template #tab>
          <SvgIcon class="text-lg" icon="ri:file-user-line" />
          <span class="ml-2">{{ $t('setting.general') }}</span>
        </template>
        <div class="max-h-[calc(100vh-11rem)] overflow-y-auto px-1 pt-4">
          <General />
        </div>
      </NTabPane>
      <NTabPane v-if="isChatGPTAPI" name="Advanced" tab="Advanced">
        <template #tab>
          <SvgIcon class="text-lg" icon="ri:equalizer-line" />
          <span class="ml-2">{{ $t('setting.advanced') }}</span>
        </template>
        <div class="max-h-[calc(100vh-11rem)] overflow-y-auto px-1 pt-4">
          <Advanced />
        </div>
      </NTabPane>
      <NTabPane name="Config" tab="Config">
        <template #tab>
          <SvgIcon class="text-lg" icon="ri:list-settings-line" />
          <span class="ml-2">{{ $t('setting.config') }}</span>
        </template>
        <div class="max-h-[calc(100vh-11rem)] overflow-y-auto px-1 pt-4">
          <About />
        </div>
      </NTabPane>
    </NTabs>
  </NModal>
</template>
