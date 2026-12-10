<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Copy, Check, Send, Trash2, Loader2, MessageSquareText } from 'lucide-vue-next'
import {
  messages, status, viewing, chatName, mine, sendMessage, clearMessages,
} from '@/lib/chat'
import type { ChatMessage } from '@/api/client'
import { cn, copyText, formatDate } from '@/lib/utils'
import { toast } from '@/lib/toast'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Dialog } from '@/components/ui/dialog'

const draft = ref('')
const sending = ref(false)
const confirmClear = ref(false)
const clearing = ref(false)
const copiedId = ref<number | null>(null)
const scroller = ref<HTMLElement | null>(null)
const composer = ref<HTMLTextAreaElement | null>(null)

const statusLabel = computed(() =>
  status.value === 'live' ? 'Live' : status.value === 'connecting' ? 'Connecting…' : 'Offline',
)

function sender(m: ChatMessage) {
  return m.name || m.addr
}

function timeLabel(iso: string) {
  const d = new Date(iso)
  const today = new Date().toDateString() === d.toDateString()
  return today ? d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) : formatDate(iso)
}

// Stick to the bottom when new text arrives, unless the user scrolled up to read.
function nearBottom() {
  const el = scroller.value
  return !el || el.scrollHeight - el.scrollTop - el.clientHeight < 120
}
function scrollToBottom() {
  const el = scroller.value
  if (el) el.scrollTop = el.scrollHeight
}
watch(
  () => messages.value.length,
  async (n, old) => {
    const stick = nearBottom() || n < old
    await nextTick()
    if (stick) scrollToBottom()
  },
)

function autosize() {
  const el = composer.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = Math.min(el.scrollHeight, 220) + 'px'
}

async function send() {
  const text = draft.value
  if (!text.trim() || sending.value) return
  sending.value = true
  try {
    await sendMessage(text)
    draft.value = ''
    await nextTick()
    autosize()
    scrollToBottom()
  } catch (e) {
    toast.error(e instanceof Error ? e.message : 'Could not send')
  } finally {
    sending.value = false
    composer.value?.focus()
  }
}

// Enter sends, Shift+Enter adds a line (ignored mid IME composition).
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    void send()
  }
}

async function copy(m: ChatMessage) {
  try {
    await copyText(m.text)
    copiedId.value = m.id
    setTimeout(() => { if (copiedId.value === m.id) copiedId.value = null }, 1500)
  } catch (e) {
    toast.error(e instanceof Error ? e.message : 'Copy failed')
  }
}

async function doClear() {
  clearing.value = true
  try {
    await clearMessages()
    confirmClear.value = false
  } catch (e) {
    toast.error(e instanceof Error ? e.message : 'Could not clear')
  } finally {
    clearing.value = false
  }
}

onMounted(() => {
  viewing.value = true
  nextTick(scrollToBottom)
})
onBeforeUnmount(() => {
  viewing.value = false
})
</script>

<template>
  <div class="flex h-[calc(100dvh-4rem-1px-2.5rem)] min-h-[420px] flex-col overflow-hidden rounded-xl border bg-card shadow-sm sm:h-[calc(100dvh-4rem-1px-3.5rem)]">
    <!-- Panel header -->
    <div class="flex flex-wrap items-center gap-3 border-b bg-muted/30 px-4 py-2.5">
      <div class="flex items-center gap-2">
        <span
          class="h-2 w-2 rounded-full"
          :class="status === 'live' ? 'bg-emerald-500' : status === 'connecting' ? 'animate-pulse bg-amber-500' : 'bg-destructive'"
        />
        <span class="label-mono text-muted-foreground">{{ statusLabel }}</span>
      </div>
      <div class="ml-auto flex items-center gap-2">
        <Input
          v-model="chatName"
          placeholder="Your name (optional)"
          class="h-8 w-40 text-xs sm:w-48"
        />
        <Button
          variant="ghost"
          size="sm"
          class="text-muted-foreground hover:text-destructive"
          :disabled="messages.length === 0"
          title="Clear for everyone"
          @click="confirmClear = true"
        >
          <Trash2 /> <span class="hidden sm:inline">Clear</span>
        </Button>
      </div>
    </div>

    <!-- Messages -->
    <div
      ref="scroller"
      class="flex-1 space-y-3 overflow-y-auto px-3 py-4 sm:px-5"
    >
      <div
        v-if="messages.length === 0"
        class="flex h-full flex-col items-center justify-center gap-3 text-center"
      >
        <div class="flex h-12 w-12 items-center justify-center rounded-full bg-muted">
          <MessageSquareText class="h-6 w-6 text-muted-foreground" />
        </div>
        <p class="max-w-xs text-sm text-muted-foreground">
          Text sent here appears instantly on every device connected to this server.
        </p>
      </div>

      <div
        v-for="m in messages"
        :key="m.id"
        class="flex"
        :class="mine.has(m.id) ? 'justify-end' : 'justify-start'"
      >
        <div
          :class="cn(
            'group relative max-w-[min(100%,42rem)] rounded-xl border px-3.5 py-2.5 shadow-sm',
            mine.has(m.id) ? 'border-primary/30 bg-primary/10' : 'bg-background',
          )"
        >
          <div class="mb-1 flex items-center gap-2 pr-7 font-mono text-[0.7rem] text-muted-foreground">
            <span
              class="truncate font-semibold text-foreground/80"
              :title="m.addr"
            >{{ sender(m) }}</span>
            <span class="text-border">·</span>
            <span
              class="shrink-0"
              :title="formatDate(m.time)"
            >{{ timeLabel(m.time) }}</span>
          </div>
          <!-- eslint-disable-next-line vue/singleline-html-element-content-newline -- pre-wrap: newlines would show -->
          <p class="whitespace-pre-wrap break-words text-sm leading-relaxed">{{ m.text }}</p>
          <button
            class="absolute right-1.5 top-1.5 rounded-md p-1.5 text-muted-foreground opacity-70 transition hover:bg-accent hover:text-foreground group-hover:opacity-100"
            :title="copiedId === m.id ? 'Copied' : 'Copy text'"
            @click="copy(m)"
          >
            <Check
              v-if="copiedId === m.id"
              class="h-3.5 w-3.5 text-emerald-500"
            />
            <Copy
              v-else
              class="h-3.5 w-3.5"
            />
          </button>
        </div>
      </div>
    </div>

    <!-- Composer -->
    <form
      class="flex items-end gap-2 border-t bg-background/60 p-3"
      @submit.prevent="send"
    >
      <textarea
        ref="composer"
        v-model="draft"
        rows="2"
        placeholder="Type or paste text to share…"
        title="Enter to send, Shift+Enter for a new line"
        class="max-h-[220px] min-h-[2.75rem] flex-1 resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
        @input="autosize"
        @keydown="onKeydown"
      />
      <Button
        type="submit"
        class="h-11"
        :disabled="sending || !draft.trim()"
      >
        <Loader2
          v-if="sending"
          class="animate-spin"
        />
        <Send v-else />
        <span class="hidden sm:inline">Send</span>
      </Button>
    </form>

    <Dialog
      :open="confirmClear"
      @update:open="(v) => !v && !clearing && (confirmClear = false)"
    >
      <div class="p-6">
        <h2 class="text-lg font-semibold">
          Clear all text
        </h2>
        <p class="mt-2 text-sm text-muted-foreground">
          This removes every message from all connected devices. It cannot be undone.
        </p>
        <div class="mt-6 flex justify-end gap-2">
          <Button
            variant="ghost"
            :disabled="clearing"
            @click="confirmClear = false"
          >
            Cancel
          </Button>
          <Button
            variant="destructive"
            :disabled="clearing"
            @click="doClear"
          >
            <Loader2
              v-if="clearing"
              class="animate-spin"
            />
            Clear for everyone
          </Button>
        </div>
      </div>
    </Dialog>
  </div>
</template>
