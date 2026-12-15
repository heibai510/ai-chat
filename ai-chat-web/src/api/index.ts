import type { AxiosProgressEvent, GenericAbortSignal } from 'axios'
import { post } from '@/utils/request'

export function fetchChatAPIProcess<T = any>(params: {
  prompt: string
  thinkingEnabled?: boolean
  signal?: GenericAbortSignal
  onDownloadProgress?: (progressEvent: AxiosProgressEvent) => void
}) {
  return post<T>({
    url: '/chat-process',
    data: { prompt: params.prompt, thinkingEnabled: params.thinkingEnabled },
    signal: params.signal,
    onDownloadProgress: params.onDownloadProgress,
  })
}

export function fetchChatConfig<T = any>() {
  return post<T>({
    url: '/config',
  })
}

export function fetchSession<T>() {
  return post<T>({
    url: '/session',
  })
}

export function fetchVerify<T>(token: string) {
  return post<T>({
    url: '/verify',
    data: { token },
  })
}

export function fetchCode<T>(phone: string) {
  return post<T>({
    url: '/v1/sms/send/code',
    data: { phone },
  })
}

export function login<T>(phone: string, code: string) {
  return post<T>({
    url: '/v1/user/login',
    data: { user_name: phone, pwd: code, type: 1 },
  })
}
