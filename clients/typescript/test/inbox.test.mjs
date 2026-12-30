import assert from 'node:assert/strict'
import test from 'node:test'
import { BellInbox, registerDevice, unregisterDevice } from '../dist/index.js'

test('push bursts during a read trigger one follow-up and never fabricate items', async () => {
  let push, release, detached = 0, count = 0
  const seen = []
  const inbox = new BellInbox({ async listInbox() {
    if (++count === 1) await new Promise(resolve => { release = resolve })
    return count === 1 ? {} : { unreadCount: '9007199254740993' }
  } }, {
    onChange(s) { seen.push(s.unreadCount) }, onError: assert.fail,
    subscribePush(fn) { push = fn; return () => { detached++ } },
  })
  await Promise.resolve()
  push({ notification_id: 'a' })
  push({ notification_id: 'b' })
  release()
  assert.deepEqual((await inbox.refresh()).items, [])
  assert.deepEqual(seen, ['0', '9007199254740993'])
  inbox.close()
  inbox.close()
  assert.equal(detached, 1)
  await assert.rejects(inbox.refresh(), { name: 'AbortError' })
})

test('mark operations use unique 500-item batches and a fresh snapshot', async () => {
  const calls = []
  const box = new BellInbox({
    async listInbox() { calls.push('list'); return {} },
    async markRead({ ids }) { calls.push(ids.length) },
    async markAllRead({ before }) { calls.push(before) },
  }, { onChange() {}, onError: assert.fail })
  await Promise.all([box.markRead(['0', ...Array.from({ length: 501 }, (_, i) => String(i))]), box.markAllRead('cutoff')])
  assert.deepEqual(calls, ['list', 500, 1, 'list', 'cutoff', 'list'])
  box.close()
})

test('close aborts reads and suppresses stale user notifications', async () => {
  let signal
  const box = new BellInbox({ async listInbox(_, s) { signal = s; return {} } }, { onChange: assert.fail, onError: assert.fail })
  const ready = box.refresh()
  await Promise.resolve()
  box.close()
  await assert.rejects(ready, { name: 'AbortError' })
  assert.ok(signal.aborted)
})

test('device registration is scoped to the active Ward session', async () => {
  const calls = []
  const ward = { async setPushToken(input) { calls.push(input) } }
  const device = { provider: 'apns', token: 'abc', environment: 'sandbox' }
  await registerDevice(ward, device)
  await unregisterDevice(ward, 'apns')
  for (const bad of [{ provider: 'apns', token: 'abc' }, { ...device, provider: 'fcm' }, { ...device, token: ' ' }]) {
    await assert.rejects(registerDevice(ward, bad), TypeError)
  }
  assert.deepEqual(calls, [device, { provider: 'apns', token: '' }])
})
