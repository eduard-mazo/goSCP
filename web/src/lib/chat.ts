// Shared state for the live text board. One stream per browser tab, kept open
// while the user is signed in, so the Text tab can show an unread count even
// while the file browser is in front.
import { ref, watch } from 'vue'
import { api, ApiError, type ChatEvent, type ChatMessage } from '@/api/client'

const NAME_KEY = 'goscp.chatName'

export const messages = ref<ChatMessage[]>([])
export const status = ref<'connecting' | 'live' | 'offline'>('offline')
export const unread = ref(0)
/** IDs of messages sent from this tab, drawn on the right like a chat app. */
export const mine = ref(new Set<number>())
/** True while the Text view is on screen; incoming messages are then "read". */
export const viewing = ref(false)
/** Optional nickname sent with each message, remembered per device. */
export const chatName = ref(localStorage.getItem(NAME_KEY) ?? '')

watch(chatName, (v) => localStorage.setItem(NAME_KEY, v.trim()))
watch(viewing, (v) => { if (v) unread.value = 0 })

let abort: AbortController | null = null

function apply(e: ChatEvent) {
  if (e.type === 'history') {
    messages.value = e.messages
  } else if (e.type === 'clear') {
    messages.value = []
    unread.value = 0
  } else if (!messages.value.some((m) => m.id === e.message.id)) {
    messages.value = [...messages.value, e.message]
    if (!viewing.value) unread.value++
  }
}

/** Open the live stream and keep it open, reconnecting with backoff. */
export function startChat() {
  if (abort) return
  const ctrl = new AbortController()
  abort = ctrl
  void (async () => {
    let delay = 1000
    while (!ctrl.signal.aborted) {
      status.value = 'connecting'
      try {
        await api.chatStream((e) => {
          status.value = 'live'
          delay = 1000
          apply(e)
        }, ctrl.signal)
      } catch (e) {
        if (ctrl.signal.aborted) break
        if (e instanceof ApiError && e.status === 401) break // signed out elsewhere
      }
      if (ctrl.signal.aborted) break
      status.value = 'offline'
      await new Promise((r) => setTimeout(r, delay))
      delay = Math.min(delay * 2, 15000)
    }
    status.value = 'offline'
  })()
}

export function stopChat() {
  abort?.abort()
  abort = null
  messages.value = []
  unread.value = 0
  mine.value = new Set()
}

export async function sendMessage(text: string) {
  const m = await api.chatPost(text, chatName.value.trim())
  mine.value = new Set(mine.value).add(m.id)
  // The stream normally delivers it first; add it here in case it is reconnecting.
  apply({ type: 'message', message: m })
}

export const clearMessages = () => api.chatClear()
