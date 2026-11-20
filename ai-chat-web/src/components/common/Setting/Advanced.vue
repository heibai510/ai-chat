<script lang="ts" setup>
import { ref } from 'vue'
import { NButton, NInput, useMessage } from 'naive-ui'
import { useSettingStore } from '@/store'
import type { SettingsState } from '@/store/modules/settings/helper'
import { t } from '@/locales'

const settingStore = useSettingStore()

const ms = useMessage()

const systemMessage = ref(settingStore.systemMessage ?? '')

function updateSettings(options: Partial<SettingsState>) {
  settingStore.updateSetting(options)
  ms.success(t('common.success'))
}

function handleReset() {
  settingStore.resetSetting()
  ms.success(t('common.success'))
  window.location.reload()
}
</script>

<template>
  <div class="mx-auto max-w-2xl space-y-6 px-1 py-2 sm:px-2">
    <div class="grid gap-2 sm:grid-cols-[7rem_minmax(0,1fr)_auto] sm:items-center sm:gap-x-4">
      <label for="setting-role" class="text-sm font-medium text-slate-700 dark:text-slate-200">{{ $t('setting.role') }}</label>
      <NInput id="setting-role" v-model:value="systemMessage" placeholder="" />
      <NButton class="justify-self-start sm:justify-self-end" size="small" text type="primary" @click="updateSettings({ systemMessage })">
        {{ $t('common.save') }}
      </NButton>
    </div>
    <div class="flex justify-end border-t border-slate-200 dark:border-slate-700 pt-6">
      <NButton size="small" @click="handleReset">
        {{ $t('common.reset') }}
      </NButton>
    </div>
  </div>
</template>
