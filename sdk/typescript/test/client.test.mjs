import assert from 'node:assert/strict'
import test from 'node:test'
import { LarkClient, HttpError } from '@luminyra/lark'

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
  assert.equal(Object.getOwnPropertyNames(LarkClient.prototype).length - 1, 43)
})

test('binds the HTTP path, body, credentials and abort signal', async () => {
  const { options, calls } = recording()
  const controller = new AbortController()
  const { signal } = controller
  const client = new LarkClient(options)
  await client.sendMessage({ conversationId: '0', peerId: 'u', clientMsgId: 'm', text: 'hi' }, signal)
  assert.equal(calls[0].method, 'POST')
  assert.equal(calls[0].url, baseUrl + 'v1/conversations/0/messages')
  assert.deepEqual(calls[0].body && JSON.parse(calls[0].body), { peerId: 'u', clientMsgId: 'm', text: 'hi' })
  assert.equal(calls[0].headers.get('Authorization'), 'Bearer current')
  assert.equal(calls[0].credentials, 'omit')
  assert.equal(calls[0].redirect, 'error')

  let sent
  const stuck = new LarkClient({ ...options, fetch: (_, init) => new Promise((_, reject) => {
    sent = init.signal
    sent.addEventListener('abort', () => reject(sent.reason))
    controller.abort()
  }) })
  await assert.rejects(stuck.sendMessage({ conversationId: '0', peerId: 'u', clientMsgId: 'm', text: 'hi' }, signal), { name: 'AbortError' })
  assert.ok(sent.aborted)
})

test('rejects invalid message IDs before sending or starting a stream', () => {
  const { options, calls } = recording()
  const client = new LarkClient(options)
  const invalid = [undefined, null, 42, '', ' ', 'a'.repeat(65), '界'.repeat(21) + 'ab', 'a\x7fb']
  for (let code = 0; code <= 32; code++) invalid.push('a' + String.fromCharCode(code) + 'b')
  for (const clientMsgId of invalid) {
    const input = { conversationId: '1', clientMsgId }
    assert.throws(() => client.sendMessage(input), TypeError)
    assert.throws(() => client.startStream(input), TypeError)
  }
  assert.equal(calls.length, 0)
})

test('preserves valid IDs including 64 UTF-8 bytes and non-ASCII whitespace', async () => {
  const { options, calls } = recording()
  const client = new LarkClient(options)
  for (const clientMsgId of ['!', 'a'.repeat(64), '界'.repeat(21) + 'a', '😀'.repeat(16), '\u00a0']) {
    const input = { conversationId: '1', clientMsgId }
    await client.sendMessage(input)
    await client.startStream(input)
    assert.equal(JSON.parse(calls.at(-2).body).clientMsgId, clientMsgId)
    assert.equal(JSON.parse(calls.at(-1).body).clientMsgId, clientMsgId)
  }
})

test('rejects service keys and reports HTTP errors', async () => {
  const options = { baseUrl: 'https://gateway.test',
    fetch: async () => Response.json({ code: 'DENIED' }, { status: 403 }) }
  for (const accessToken of ['sk_example', 'ward_sk_example', 'till_sk_example', 'parley_sk_example', 'berth_enroll_example', 'my-app_enroll_example']) {
    await assert.rejects(new LarkClient({ ...options, accessToken }).sendMessage({ conversationId: '0', peerId: 'u', clientMsgId: 'm', text: 'hi' }), TypeError)
  }
  await assert.rejects(new LarkClient({ ...options, accessToken: 'user' }).sendMessage({ conversationId: '0', peerId: 'u', clientMsgId: 'm', text: 'hi' }),
    error => error instanceof HttpError && error.status === 403 && error.code === 'DENIED')
})
