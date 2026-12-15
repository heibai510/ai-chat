import { ref } from 'vue'

const key = 'ai-chat.thinkingEnabled'
export const thinkingEnabled = ref(readSaved() ?? false)

function readSaved() {
  try {
    const value = localStorage.getItem(key)
    if (value === 'true' || value === 'false')
      return value === 'true'
  }
  catch {
    // 禁用浏览器存储时仍可在当前页面内切换。
  }
}

function save(value: boolean) {
  thinkingEnabled.value = value
  try {
    localStorage.setItem(key, String(value))
  }
  catch {
    // 保留内存中的选择。
  }
}

export function toggleThinking() {
  save(!thinkingEnabled.value)
}

window.addEventListener('storage', (event) => {
  if (event.key === key && (event.newValue === 'true' || event.newValue === 'false'))
    thinkingEnabled.value = event.newValue === 'true'
})

