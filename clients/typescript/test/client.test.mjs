import assert from 'node:assert/strict'
import test from 'node:test'
import { BellClient, HttpError } from '@luminyra/bell'

const baseUrl = 'https://gateway.test/api/'
function recording(...responses) {
  const calls = []
  const fetch = async (url, init) => {
    calls.push({ url, ...init })
    return responses.shift() ?? Response.json({})
  }
  return { options: { baseUrl, fetch, accessToken: 'current' }, calls }
}

test('only the reviewed user methods are exposed', () => {
  assert.equal(Object.getOwnPropertyNames(BellClient.prototype).length - 1, 6)
})

test('binds the HTTP path, body, credentials and abort signal', async () => {
  const { options, calls } = recording()
  const signal = new AbortController().signal
  const client = new BellClient(options)
  await client.listInbox({ pageSize: 2, unreadOnly: true }, signal)
  assert.equal(calls[0].method, 'GET')
  assert.equal(calls[0].url, baseUrl + 'v1/inbox?pageSize=2&unreadOnly=true')
  assert.deepEqual(calls[0].body && JSON.parse(calls[0].body), undefined)
  assert.equal(calls[0].headers.get('Authorization'), 'Bearer current')
  assert.equal(calls[0].credentials, 'omit')
  assert.equal(calls[0].redirect, 'error')
  assert.equal(calls[0].signal, signal)
  await client.updatePreferences({ preferences: { locale: 'zh' } })
  assert.deepEqual(JSON.parse(calls[1].body), { locale: 'zh' })
  assert.equal(calls[1].url, baseUrl + 'v1/preferences')
})

test('invalid configuration and missing credentials fail before fetch', async () => {
  const { options, calls } = recording()
  for (const url of ['https://key@example.test/', 'http://example.test', 'https://example.test/#token']) {
    assert.throws(() => new BellClient({ ...options, baseUrl: url }), TypeError)
  }
  for (const accessToken of ['ward_sk_example', 'parley_sk_example', 'sk_example', 'rk_example', 'mk_example', 'Bearer token']) {
    await assert.rejects(new BellClient({ ...options, accessToken }).listInbox(), TypeError)
  }
  await assert.rejects(new BellClient({ ...options, accessToken: undefined }).listInbox(), {
    name: 'HttpError', code: 'UNAUTHENTICATED', status: 401,
  })
  assert.equal(calls.length, 0)
})

test('HTTP failures retain the service reason, details and retry hint', async () => {
  const problem = { message: 'Slow down', code: 8, details: [{ reason: 'RATE_LIMITED' }] }
  const { options } = recording(
    Response.json(problem, { status: 429, headers: { 'Retry-After': '10' } }),
    new Response('bad gateway', { status: 502 }), new Response('bad JSON'),
  )
  const client = new BellClient(options)
  await assert.rejects(client.listInbox(), error => {
    assert.ok(error instanceof HttpError)
    assert.equal(error.code, 'RATE_LIMITED')
    assert.equal(error.message, 'Slow down')
    assert.deepEqual(error.details, problem)
    assert.equal(error.retryAfter, '10')
    return true
  })
  await assert.rejects(client.listInbox(), { code: 'HTTP_502' })
  await assert.rejects(client.listInbox(), { code: 'INVALID_JSON' })
})
