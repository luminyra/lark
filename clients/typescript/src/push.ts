import pb from 'protobufjs/minimal.js'
import { enums, fields, tags, type LarkPush } from './push.generated.js'

export type { LarkPush }
export interface PushFrame {
  command: number
  payload: Uint8Array
}

function timestamp({ seconds = '0', nanos = 0 }: Record<string, unknown>): string {
  if (typeof nanos !== 'number' || nanos < 0 || nanos >= 1e9) throw new RangeError('Invalid nanos')
  const base = new Date(Number(seconds) * 1000).toISOString().slice(0, -5)
  const fraction = String(nanos).padStart(9, '0').replace(/(000)+$/, '')
  return base + (fraction ? '.' + fraction : '') + 'Z'
}

// Use the minimal wire reader and the field table produced from socket.proto.
// Nested readers are bounded by their own length-delimited payload.
function decode(type: string, bytes: Uint8Array): Record<string, unknown> {
  const reader = pb.Reader.create(bytes)
  const output: Record<string, unknown> = {}
  const descriptor = type === 'attributes' ? attributeFields : fields[type]
  while (reader.pos < reader.len) {
    const tag = reader.uint32()
    if (!(tag >>> 3)) throw new TypeError('Invalid protobuf tag')
    const field = descriptor[tag >>> 3]
    if (!field) {
      reader.skipType(tag & 7)
      continue
    }
    const [name, kind, repeated] = field
    const numeric = ['int32', 'int64', 'bool'].includes(kind) || enums[kind]
    if ((tag & 7) !== (numeric ? 0 : 2)) throw new TypeError('Invalid wire type for ' + name)
    let value: unknown
    switch (kind) {
      case 'int64': value = reader.int64().toString(); break
      case 'int32': value = reader.int32(); break
      case 'bool': value = reader.bool(); break
      case 'string': value = reader.string(); break
      case 'bytes': {
        const data = reader.bytes()
        value = pb.util.base64.encode(data, 0, data.length)
        break
      }
      case 'Timestamp': value = timestamp(decode(kind, reader.bytes())); break
      case 'attributes': {
        const { key = '', value = '' } = decode(kind, reader.bytes())
        const map = (output[name] ??= Object.create(null)) as Record<string, unknown>
        map[String(key)] = value
        continue
      }
      default:
        if (enums[kind]) {
          // Keep the number of a value newer than this client.
          const number = reader.int32()
          value = enums[kind][number] ?? String(number)
        } else value = decode(kind, reader.bytes())
    }
    if (repeated) ((output[name] ??= []) as unknown[]).push(value)
    else output[name] = value
  }
  return output
}

const attributeFields: typeof fields[string] = { 1: ['key', 'string'], 2: ['value', 'string'] }

/** Decode Lark pushes on a shared Pier connection. Other commands are ignored. */
export function decodePush({ command, payload }: PushFrame): LarkPush | undefined {
  const type = tags[command]
  if (!type) return undefined
  return { type, command, data: decode(type, payload) } as LarkPush
}
