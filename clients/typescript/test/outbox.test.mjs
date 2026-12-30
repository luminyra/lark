import assert from 'node:assert/strict'
import test from 'node:test'
import { LarkOutbox } from '@luminyra/lark'

const message = clientMsgId => ({ conversationId: '1', clientMsgId, text: 'hello' })

test('flush is single flight, keeps the failed head and resumes in order', async () => {
  const calls = []
  const client = { async sendMessage(input) {
    calls.push(input.clientMsgId)
    assert.equal(input.text, 'hello')
    if (calls.length === 2) throw new Error('offline')
    return { duplicate: calls.length === 3 }
  } }
  const queue = new LarkOutbox(client, 'a')
  for (const id of ['1', '2', '3']) {
    const input = message(id)
    queue.enqueue(input)
    input.text = 'edited'
  }
  assert.throws(() => queue.enqueue(message('3')), /Duplicate/)
  assert.throws(() => queue.enqueue(message(' ')), /message ID/)
  const pending = queue.flush()
  assert.equal(queue.flush(), pending)
  await assert.rejects(pending, /offline/)
  const saved = queue.snapshot()
  assert.throws(() => new LarkOutbox(client, 'b', saved), /owner/)
  const restored = new LarkOutbox(client, 'a', saved)
  saved.pending[0].text = 'edited'
  assert.deepEqual(await restored.flush(), [{ duplicate: true }, { duplicate: false }])
  assert.deepEqual(calls, ['1', '2', '2', '3'])
  assert.deepEqual(restored.snapshot().pending, [])
})

test('closing during a send prevents replay under a new session', async () => {
  const queue = new LarkOutbox({ async sendMessage(_, signal) {
    queue.close()
    assert.ok(signal.aborted)
    return {}
  } }, 'a')
  queue.enqueue(message('1'))
  queue.enqueue(message('2'))
  await assert.rejects(queue.flush(), { name: 'AbortError' })
  assert.deepEqual(queue.snapshot().pending, [])
  await assert.rejects(queue.flush(), { name: 'AbortError' })
})
