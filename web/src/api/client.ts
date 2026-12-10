// Typed client for the goSCP backend API. The bearer token is held in
// localStorage so it survives reloads but never leaves the browser.

export interface Entry {
  name: string
  path: string
  isDir: boolean
  size: number
  modTime: string
  mode: string
}

export interface Listing {
  path: string
  parent: string
  entries: Entry[]
}

export interface Usage {
  root: string
  totalSize: number
  fileCount: number
  dirCount: number
}

export interface ChatMessage {
  id: number
  text: string
  /** Optional sender nickname. */
  name?: string
  /** Sender IP as seen by the server. */
  addr: string
  time: string
}

export type ChatEvent =
  | { type: 'history'; messages: ChatMessage[] }
  | { type: 'message'; message: ChatMessage }
  | { type: 'clear' }

/** Progress callback for uploads: 0..1, plus byte counts. */
export type ProgressFn = (ratio: number, loaded: number, total: number) => void

const TOKEN_KEY = 'goscp.token'

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) ?? ''
}

export function setToken(token: string): void {
  localStorage.setItem(TOKEN_KEY, token)
}

export function clearToken(): void {
  localStorage.removeItem(TOKEN_KEY)
}

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message)
    this.name = 'ApiError'
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('Authorization', `Bearer ${getToken()}`)

  const res = await fetch(`/api/v1${path}`, { ...init, headers })
  if (res.status === 204) return undefined as T
  const body = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new ApiError(res.status, body?.error ?? res.statusText)
  }
  return body as T
}

export const api = {
  /**
   * Exchange a login password for the bearer token via POST /api/v1/token.
   * Public endpoint (no Authorization header) — it is how a client obtains the
   * token. Throws ApiError(404) when password login is disabled on the server.
   */
  async requestToken(password: string): Promise<string> {
    const res = await fetch('/api/v1/token', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password }),
    })
    const body = await res.json().catch(() => ({}))
    if (!res.ok) {
      throw new ApiError(res.status, body?.error ?? res.statusText)
    }
    return (body as { token: string }).token
  },

  /**
   * Validate the current token by hitting a cheap authenticated endpoint. Not
   * /usage: that walks the whole root and can take minutes on a big tree.
   */
  async checkAuth(): Promise<boolean> {
    try {
      await request('/health')
      return true
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) return false
      throw e
    }
  },

  /**
   * Root-wide statistics. Slow on large trees (full recursive walk), so callers
   * should never block rendering on it; aborting the signal also stops the walk
   * on the server.
   */
  usage: (signal?: AbortSignal) => request<Usage>('/usage', { signal }),

  /** Recursively computed size + counts for a single directory (or file). */
  dirSize: (path: string, signal?: AbortSignal) =>
    request<Usage>(`/dirsize?path=${encodeURIComponent(path)}`, { signal }),

  list: (path: string) =>
    request<Listing>(`/files?path=${encodeURIComponent(path)}`),

  mkdir: (path: string, name: string) =>
    request<Entry>('/mkdir', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, name }),
    }),

  rename: (path: string, name: string) =>
    request<Entry>('/rename', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, name }),
    }),

  remove: (path: string) =>
    request<void>(`/files?path=${encodeURIComponent(path)}`, {
      method: 'DELETE',
    }),

  /**
   * Start a native browser download. We fetch a short-lived signed URL (the
   * bearer token never goes in a URL) and point the browser at it, so the save
   * dialog / mobile prompt appears immediately and the file streams straight to
   * disk with the browser's own progress and resume, instead of being buffered
   * into a Blob in memory first.
   */
  async download(path: string, name: string): Promise<void> {
    const { url } = await request<{ url: string }>(
      `/download/link?path=${encodeURIComponent(path)}`,
    )
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.rel = 'noopener'
    document.body.appendChild(a)
    a.click()
    a.remove()
  },

  chatPost: (text: string, name: string) =>
    request<ChatMessage>('/chat', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text, name }),
    }),

  chatClear: () => request<void>('/chat', { method: 'DELETE' }),

  /**
   * Follow the live chat feed (Server-Sent Events). Read with fetch rather than
   * EventSource, which cannot send the Authorization header, so the token
   * never goes in a URL. Resolves when the server ends the stream; rejects on
   * network errors or when the signal aborts.
   */
  async chatStream(onEvent: (e: ChatEvent) => void, signal: AbortSignal): Promise<void> {
    const res = await fetch('/api/v1/chat/stream', {
      headers: { Authorization: `Bearer ${getToken()}`, Accept: 'text/event-stream' },
      signal,
      cache: 'no-store',
    })
    if (!res.ok || !res.body) {
      const body = await res.json().catch(() => ({}))
      throw new ApiError(res.status, body?.error ?? res.statusText)
    }
    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    let buf = ''
    for (;;) {
      const { value, done } = await reader.read()
      if (done) return
      buf += decoder.decode(value, { stream: true })
      let end: number
      while ((end = buf.indexOf('\n\n')) >= 0) {
        const block = buf.slice(0, end)
        buf = buf.slice(end + 2)
        let event = 'message'
        let data = ''
        for (const line of block.split('\n')) {
          if (line.startsWith('event: ')) event = line.slice(7)
          else if (line.startsWith('data: ')) data += line.slice(6)
        }
        if (!data) continue // heartbeat comment
        const payload = JSON.parse(data)
        if (event === 'history') onEvent({ type: 'history', messages: payload.messages ?? [] })
        else if (event === 'message') onEvent({ type: 'message', message: payload.message })
        else if (event === 'clear') onEvent({ type: 'clear' })
      }
    }
  },

  /**
   * Upload one or more files into the given directory. Uses XHR (not fetch) so
   * we can surface real upload progress to the UI. The server streams each file
   * straight to disk, so the request completes right after the last byte.
   */
  upload(dir: string, files: FileList | File[], onProgress?: ProgressFn): Promise<void> {
    return new Promise((resolve, reject) => {
      const form = new FormData()
      for (const f of Array.from(files)) form.append('files', f)

      const xhr = new XMLHttpRequest()
      xhr.open('POST', `/api/v1/upload?path=${encodeURIComponent(dir)}`)
      xhr.setRequestHeader('Authorization', `Bearer ${getToken()}`)

      xhr.upload.onprogress = (e) => {
        if (onProgress && e.lengthComputable) {
          onProgress(e.loaded / e.total, e.loaded, e.total)
        }
      }
      xhr.onerror = () => reject(new ApiError(0, 'network error during upload'))
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          resolve()
          return
        }
        let msg = 'upload failed'
        try {
          msg = JSON.parse(xhr.responseText)?.error ?? msg
        } catch {
          /* non-JSON error body */
        }
        reject(new ApiError(xhr.status, msg))
      }
      xhr.send(form)
    })
  },
}
