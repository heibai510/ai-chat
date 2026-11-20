<script setup lang='ts'>
import { NLayout, NLayoutContent } from 'naive-ui'
import { useRouter } from 'vue-router'
import { useChatStore } from '@/store'

const router = useRouter()
const chatStore = useChatStore()

router.replace({ name: 'Chat', params: { uuid: chatStore.active } })
</script>

<template>
  <div class="h-full bg-white dark:bg-slate-950">
    <div class="h-full overflow-hidden bg-white dark:bg-slate-950">
      <NLayout class="z-40 h-full transition" has-sider>
        <NLayoutContent class="h-full">
          <RouterView v-slot="{ Component, route }">
            <component :is="Component" :key="route.fullPath" />
          </RouterView>
        </NLayoutContent>
      </NLayout>
    </div>
  </div>
</template>
