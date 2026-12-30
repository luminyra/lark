import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { setImmediate } from 'node:timers/promises'
import pb from 'protobufjs'
import { LarkRealtime, decodePush } from '@luminyra/lark'

const root = new pb.Root()
root.addJSON(pb.common['google/protobuf/timestamp.proto'].nested)
for (const file of ['resources', 'socket']) {
  const url = new URL('../../../api/proto/lark/chat/v1/' + file + '.proto', import.meta.url)
  pb.parse(readFileSync(url, 'utf8'), root)
}
root.resolveAll()
const names = ['MessagePush', 'ConversationNotice', 'ReadReceipt', 'TypingNotice', 'ChangeNotice', 'StreamDelta', 'StreamNotice']
function frame(name, data) {
  const type = root.lookupType('lark.chat.v1.' + name)
  return { command: 98305 + names.indexOf(name), payload: type.encode(type.fromObject(data)).finish() }
}

const conversationId = '9007199254740993'
const message = seq => ({ conversationId, seq })
const fail = error => assert.fail(error)
const active = { conversationId, streamId: '31', state: 'STREAM_STATE_ACTIVE' }

test('decodes all seven socket commands and preserves ProtoJSON representations', () => {
  const data = [
    { message: { ...message('3'), mentions: ['one', 'two'], kind: 'MESSAGE_KIND_CUSTOM',
      custom: { data: 'AP8=' }, createTime: { seconds: '0', nanos: 123456789 } } },
    { conversationId, maxSeq: '8' }, { conversationId, readSeq: '5' }, { conversationId, typing: true },
    { conversationId, type: 'CHANGE_TYPE_LEFT' }, { conversationId, text: '🙂' }, { stream: active },
  ]
  for (const [index, name] of names.entries()) {
    const decoded = decodePush(frame(name, data[index]))
    assert.equal(decoded.type, name)
    if (index === 0) data[index].message.createTime = '1970-01-01T00:00:00.123456789Z'
    assert.deepEqual(decoded.data, data[index])
  }
  const system = decodePush(frame('MessagePush', { message: { system: { attributes: { x: '123' } } } }))
  assert.equal(system.data.message.system.attributes.x, '123')
  assert.equal(decodePush({ command: 123, payload: new Uint8Array() }), undefined)
  assert.throws(() => decodePush({ command: 98305, payload: Uint8Array.of(10, 4) }))
})

test('serializes a gap, a duplicate and paged sync with lossless int64 sequences', async () => {
  const requests = []
  const events = []
  const changes = []
  const checkpoint = { cursor: 'a', sequences: { [conversationId]: '9007199254740992' } }
  const rt = new LarkRealtime({
    async pullMessages(input) {
      assert.equal(input.direction, 'DIRECTION_FORWARD')
      assert.equal(input.conversationId, conversationId)
      requests.push(input.fromSeq)
      return { messages: [message(input.fromSeq)], hasMore: true }
    },
    async sync({ cursor }) {
      return cursor === 'a' ? { cursor: 'b', hasMore: true, changes: [{ type: 'CHANGE_TYPE_READ' }] } :
        { cursor: 'c', conversations: [{ conversationId, maxSeq: '9007199254740997' }] }
    },
  }, { checkpoint, onPush: event => events.push(event), onChange: change => changes.push(change), onError: fail })
  const pushed = frame('MessagePush', { message: message('9007199254740995') })
  await Promise.all([
    rt.receive(pushed), rt.receive(pushed),
    rt.receive(frame('ConversationNotice', { conversationId, maxSeq: '9007199254740996' })),
    rt.receive(frame('ChangeNotice', { conversationId })),
  ])
  assert.deepEqual(requests, ['9007199254740993', '9007199254740994', '9007199254740996', '9007199254740997'])
  assert.deepEqual(events.filter(e => e.type === 'MessagePush').map(e => e.data.message.seq),
    [requests[0], requests[1], '9007199254740995', requests[2], requests[3]])
  assert.deepEqual(rt.checkpoint, { cursor: 'c', sequences: { [conversationId]: '9007199254740997' } })
  assert.equal(changes[0].type, 'CHANGE_TYPE_READ')
  rt.close()
})

test('deduplicates, replaces and restores stream deltas before applying the next update', async () => {
  const streams = []
  const rt = new LarkRealtime({
    async getStream({ streamId }) {
      assert.equal(streamId, active.streamId)
      return { ...active, nextIndex: 4, text: 'restored' }
    },
  }, { onStream: stream => streams.push(stream), onError: fail })
  const delta = (index, text, replace) => rt.receive(frame('StreamDelta', { ...active, index, text, replace }))
  await rt.receive(frame('StreamNotice', { stream: active }))
  await delta(0, 'hi')
  await delta(0, 'duplicate')
  await delta(1, 'clean', true)
  await delta(4, '!')
  await rt.receive(frame('StreamNotice', { stream: { ...active, state: 'STREAM_STATE_FINISHED', seq: '8' } }))
  await delta(5, 'late')
  assert.deepEqual(streams.map(s => s.text), [undefined, 'hi', 'clean', 'restored', 'restored!', undefined])
  assert.equal(streams.at(-1).state, 'STREAM_STATE_FINISHED')
  rt.close()
})

test('recovers active and disappeared streams across reconnects, reports failures and detaches', async () => {
  let listener, attempts = 0
  const streams = [], errors = []
  const rt = new LarkRealtime({
    async sync() {
      if (++attempts === 1) return { cursor: 'a', hasMore: true }
      return { cursor: 'b' }
    },
    async listStreams({ pageToken }) {
      if (attempts === 2) return pageToken ? { streams: [active] } : { nextPageToken: 'more' }
      return {}
    },
    async getStream() { return { ...active, state: 'STREAM_STATE_ABORTED' } },
  }, {
    checkpoint: { cursor: 'a' }, conversations: [conversationId],
    onStream: stream => streams.push(stream.state), onError: error => errors.push(error),
  })
  rt.attach({ subscribe(callbacks) { listener = callbacks; return () => { listener = undefined } } })
  listener.onConnected()
  listener.onConnected()
  listener.onConnected()
  await setImmediate()
  assert.match(errors[0].message, /Stalled sync/)
  assert.deepEqual(streams, ['STREAM_STATE_ACTIVE', 'STREAM_STATE_ABORTED'])
  rt.close()
  assert.equal(listener, undefined)
  await assert.rejects(rt.recover(), { name: 'AbortError' })
})

test('close cancels recovery without applying stale results', async () => {
  let request
  const rt = new LarkRealtime({
    async sync(_, signal) {
      request = signal
      await setImmediate()
      return { cursor: 'after' }
    },
  }, { onError: fail })
  const work = rt.recover()
  await Promise.resolve()
  rt.close()
  await assert.rejects(work, { name: 'AbortError' })
  assert.equal(request.aborted, true)
  assert.equal(rt.checkpoint.cursor, undefined)
})

test('keeps the number of a push value newer than this client', () => {
  const push = decodePush({ command: 98309, payload: new Uint8Array([8, 1, 16, 99]) })
  assert.equal(push.data.type, '99')
})
