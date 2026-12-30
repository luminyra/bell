import type { Bell, BellClient } from './bell.js'

export type BellDevice =
  | { provider: 'fcm' | 'wns'; token: string; environment?: never }
  | { provider: 'apns'; token: string; environment: 'sandbox' | 'production' }

type DeviceSession = {
  setPushToken(input: { provider: string; token: string; environment?: string }, signal?: AbortSignal): Promise<unknown>
}

export async function registerDevice(session: DeviceSession, device: BellDevice, signal?: AbortSignal): Promise<void> {
  const { provider, token, environment } = device
  if (!['apns', 'fcm', 'wns'].includes(provider) || typeof token !== 'string' || !/^[!-~]{1,2048}$/.test(token)
    || (provider === 'apns' ? environment !== 'sandbox' && environment !== 'production' : environment !== undefined)) {
    throw new TypeError('Invalid notification device')
  }
  await session.setPushToken({ provider, token, environment }, signal)
}

export async function unregisterDevice(session: DeviceSession, provider: BellDevice['provider'], signal?: AbortSignal): Promise<void> {
  if (!['apns', 'fcm', 'wns'].includes(provider)) throw new TypeError('Invalid notification provider')
  await session.setPushToken({ provider, token: '' }, signal)
}

export type BellSnapshot = { items: Bell.InboxItem[]; unreadCount: string; nextPageToken?: string }
export interface BellWatchOptions {
  onChange(snapshot: BellSnapshot): void
  onError(error: unknown): void
  subscribePush?(listener: (data: { notification_id?: string }) => void): () => void
  pollMs?: number
  unreadOnly?: boolean
  pageSize?: number
}

type InboxClient = Pick<BellClient, 'listInbox' | 'markRead' | 'markAllRead'>

/** One session's first inbox page. Beam and polling are invalidation signals only. */
export class BellInbox {
  readonly #stop = new AbortController()
  readonly #client: InboxClient
  readonly #options: BellWatchOptions
  readonly #unsubscribe?: () => void
  readonly #timer?: ReturnType<typeof setInterval>
  #tail = Promise.resolve()
  #queued?: Promise<BellSnapshot>

  constructor(client: InboxClient, options: BellWatchOptions) {
    this.#client = client
    this.#options = options
    if (options.pollMs !== undefined && (!Number.isSafeInteger(options.pollMs) || options.pollMs < 1000 || options.pollMs > 2147483647)) {
      throw new RangeError('Expected a polling interval of at least one second')
    }
    const invalidate = () => {
      if (!this.#stop.signal.aborted && !this.#queued) {
        void this.refresh().catch(error => {
          if (!this.#stop.signal.aborted) options.onError(error)
        })
      }
    }
    this.#unsubscribe = options.subscribePush?.(data => { if (data.notification_id) invalidate() })
    if (options.pollMs) this.#timer = setInterval(invalidate, options.pollMs)
    invalidate()
  }

  refresh(): Promise<BellSnapshot> {
    if (!this.#queued) {
      this.#queued = this.#enqueue(async signal => {
        this.#queued = undefined
        return this.#read(signal)
      })
    }
    return this.#queued
  }

  markRead(ids: readonly string[]): Promise<BellSnapshot> {
    const distinct = [...new Set(ids)]
    return this.#enqueue(async signal => {
      if (!distinct.length || distinct.some(id => !id)) throw new TypeError('Expected inbox item IDs')
      for (let i = 0; i < distinct.length; i += 500) {
        signal.throwIfAborted()
        await this.#client.markRead({ ids: distinct.slice(i, i + 500) }, signal)
      }
      return this.#read(signal)
    })
  }

  markAllRead(before?: string): Promise<BellSnapshot> {
    return this.#enqueue(async signal => {
      await this.#client.markAllRead({ before }, signal)
      return this.#read(signal)
    })
  }

  close(): void {
    if (this.#stop.signal.aborted) return
    this.#stop.abort()
    clearInterval(this.#timer)
    this.#unsubscribe?.()
  }

  #enqueue(run: (signal: AbortSignal) => Promise<BellSnapshot>): Promise<BellSnapshot> {
    const { signal } = this.#stop
    const next = this.#tail.then(() => {
      signal.throwIfAborted()
      return run(signal)
    })
    this.#tail = next.then(() => {}, () => {})
    return next
  }

  async #read(signal: AbortSignal): Promise<BellSnapshot> {
    signal.throwIfAborted()
    const { unreadOnly, pageSize } = this.#options
    const { items = [], unreadCount = '0', nextPageToken } = await this.#client.listInbox({ unreadOnly, pageSize }, signal)
    signal.throwIfAborted()
    const snapshot = { items, unreadCount, nextPageToken }
    this.#options.onChange(snapshot)
    return snapshot
  }
}
