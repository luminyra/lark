import { LarkClient, type HttpOptions } from '@luminyra/lark'

declare const options: HttpOptions
new LarkClient(options).sendMessage({ conversationId: '0', peerId: 'u', clientMsgId: 'm', text: 'hi' })
// @ts-expect-error Streams require a client message ID for retries.
new LarkClient(options).startStream({ conversationId: '1' })
// @ts-expect-error int64 identifiers must remain lossless.
new LarkClient(options).sendMessage({ conversationId: 1, clientMsgId: 'm' })

import { LarkRealtime, decodePush, type PushSource } from '@luminyra/lark'
declare const source: PushSource
const realtime = new LarkRealtime(new LarkClient(options), { onError: console.error })
realtime.attach(source)
const event = decodePush({ command: 98305, payload: new Uint8Array() })
if (event?.type === 'MessagePush') {
  const sequence: string | undefined = event.data.message?.seq
  // @ts-expect-error A message is not a stream delta.
  event.data.index
}
