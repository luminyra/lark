// Only the reviewed user-facing methods enter the browser SDK. Load the
// original service contracts, without backend-only RPCs.
import { readFileSync, writeFileSync } from 'node:fs'
import pb from 'protobufjs'

const files = JSON.parse(readFileSync(new URL('../../rpc.json', import.meta.url), 'utf8'))

const scalar = {
  string: 'string', bytes: 'string', bool: 'boolean',
  int32: 'number', uint32: 'number', sint32: 'number', fixed32: 'number', sfixed32: 'number',
  int64: 'string', uint64: 'string', sint64: 'string', fixed64: 'string', sfixed64: 'string',
  float: 'number', double: 'number',
  '.google.protobuf.Timestamp': 'string', '.google.protobuf.Duration': 'string',
  '.google.protobuf.Struct': 'Record<string, unknown>', '.google.protobuf.Value': 'unknown',
  '.google.protobuf.Empty': 'Record<string, never>',
}

function schema(name, files) {
  const root = new pb.Root()
  const seen = new Map()
  function load(file) {
    if (seen.has(file)) return seen.get(file)
    if (pb.common[file]) {
      root.addJSON(pb.common[file].nested)
      seen.set(file, null)
      return
    }
    if (!file.startsWith(name + '/')) return
    const url = new URL('../../../api/proto/' + file, import.meta.url)
    const parsed = pb.parse(readFileSync(url, 'utf8'), root)
    seen.set(file, parsed.package)
    for (const dependency of parsed.imports ?? []) load(dependency)
    return parsed.package
  }
  const selected = []
  for (const [file, services] of Object.entries(files)) {
    const pkg = load(name + '/' + file + '.proto')
    for (const [service, methods] of Object.entries(services)) {
      const api = root.lookupService(pkg + '.' + service)
      for (const method of methods.split(' ')) {
        const rpc = api.methods[method]
        if (!rpc) throw new Error('Missing RPC: ' + service + '.' + method)
        selected.push(rpc)
      }
    }
  }
  load('lark/chat/v1/socket.proto')
  root.resolveAll()
  return { selected, root }
}

function generate(client, files) {
  const { selected, root } = schema(client.toLowerCase(), files)
  const types = new Map()
  const required = new Map()
  function typeOf(type, prefix = '') {
    if (scalar[type.fullName]) return scalar[type.fullName]
    if (types.has(type.name) && types.get(type.name) !== type) throw new Error('Conflicting ' + type.fullName)
    types.set(type.name, type)
    return prefix + type.name
  }

  const output = ['export class ' + client + 'Client {', '  readonly #http: Http']
  output.push('', '  constructor(options: HttpOptions) {',
    '    this.#http = new Http(options)')
  output.push('  }')

  for (const rpc of selected) {
    const opts = rpc.options
    const verb = ['get', 'post', 'put', 'patch', 'delete'].find(v => opts['(google.api.http).' + v])
    const path = opts['(google.api.http).' + verb]
    const body = opts['(google.api.http).body']
    const open = opts['(trans.v1.access).public'] === true
    const scopes = opts['(trans.v1.access).scopes'] ?? []
    const namedBody = body && body !== '*'
    if (!verb || (namedBody && !rpc.resolvedRequestType.fields[body]) || open || [scopes].flat().some(s => s !== 'ward.user')) {
      throw new Error('Review binding or scope: ' + rpc.fullName)
    }
    const fields = []
    const template = path.replace(/\{(\w+)\}/g, (_, field) => {
      const key = field.replace(/_(\w)/g, (_, c) => c.toUpperCase())
      if (!rpc.resolvedRequestType.fields[key]) throw new Error('Invalid path: ' + path)
      fields.push(key)
      return '${segment(' + key + ')}'
    })
    if (template.replace(/\$\{[^}]+\}/g, '').includes('{')) throw new Error('Unsupported binding: ' + path)
    const requiredFields = [...fields]
    if (namedBody) requiredFields.push(body)
    // These retry keys are mandatory even though proto3 declares scalar fields.
    if (['SendMessage', 'StartStream'].includes(rpc.name)) requiredFields.push('clientMsgId')
    for (const field of requiredFields) {
      if (!rpc.resolvedRequestType.fields[field]) throw new Error('Missing field: ' + rpc.fullName + '.' + field)
    }
    if (requiredFields.length) required.set(rpc.resolvedRequestType, requiredFields)
    const method = rpc.name[0].toLowerCase() + rpc.name.slice(1)
    const input = typeOf(rpc.resolvedRequestType, client + '.')
    const response = typeOf(rpc.resolvedResponseType, client + '.')
    output.push('', '  ' + method + '(input: ' + input + (requiredFields.length ? '' : ' = {}') + ', signal?: AbortSignal): Promise<' + response + '> {')
    if (requiredFields.includes('clientMsgId')) output.push('    checkClientMsgId(input.clientMsgId)')
    if (fields.length) output.push('    const { ' + fields.join(', ') + ', ...rest } = input')
    const data = namedBody ? 'input.' + body : fields.length ? 'rest' : 'input'
    output.push("    return this.#http.request('" + verb.toUpperCase() + "', `" + template + "`, " + data + ", { signal })", '  }')
  }
  const commands = root.lookupEnum('lark.chat.v1.Command')
  const pushes = Object.entries(commands.values).filter(([, id]) => id >= 0x18000 && id < 0x20000)
  const union = []
  const tags = {}
  const fields = {}
  const enums = {}
  function describe(type) {
    if (type instanceof pb.Enum) {
      enums[type.name] = { ...type.valuesById }
      return
    }
    if (fields[type.name]) return
    fields[type.name] = {}
    for (const field of type.fieldsArray) {
      const ref = field.resolvedType
      const kind = ref?.name ?? field.type
      if (ref) describe(ref)
      else if (!['int64', 'int32', 'string', 'bool', 'bytes'].includes(kind)) throw new Error('Unsupported push field: ' + field.fullName)
      if ((field.map && (kind !== 'string' || field.keyType !== 'string')) ||
          (field.repeated && !ref && kind !== 'string')) throw new Error('Unsupported collection: ' + field.fullName)
      fields[type.name][field.id] = [field.name, field.map ? 'attributes' : kind, ...(field.repeated ? [true] : [])]
    }
  }
  for (const [key, id] of pushes) {
    const name = key.slice('COMMAND_'.length).toLowerCase().replace(/(^|_)(.)/g, (_, start, c) => c.toUpperCase())
    const type = root.lookupType('lark.chat.v1.' + name)
    describe(type)
    union.push("  | { type: '" + name + "', command: " + id + ", data: " + typeOf(type, 'Lark.') + ' }')
    tags[id] = name
  }
  output.push('}', '', 'export namespace ' + client + ' {')
  for (const type of types.values()) {
    if (type instanceof pb.Enum) {
      output.push('  export type ' + type.name + ' = ' + Object.keys(type.values).map(v => "'" + v + "'").join(' | '), '')
      continue
    }
    const fields = []
    for (const field of type.fieldsArray) {
      let ts = field.resolvedType ? typeOf(field.resolvedType) : scalar[field.type]
      if (!ts) throw new Error('Unsupported field: ' + field.fullName)
      if (field.map) ts = 'Record<string, ' + ts + '>'
      else if (field.repeated) ts += '[]'
      const optional = required.get(type)?.includes(field.name) ? '' : '?'
      fields.push('    ' + field.name + optional + ': ' + ts)
    }
    if (fields.length) output.push('  export interface ' + type.name + ' {', ...fields, '  }', '')
    else output.push('  export type ' + type.name + ' = Record<string, never>', '')
  }
  output.pop()
  output.push('}', '')
  const descriptors = ["import type { Lark } from './lark.js'", '', 'export type LarkPush =', ...union,
    '', 'export const tags: Record<number, string> = ' + JSON.stringify(tags),
    'export const enums: Record<string, Record<number, string>> = ' + JSON.stringify(enums),
    'export const fields: Record<string, Record<number, [string, string, boolean?]>> = {',
    ...Object.entries(fields).map(([name, members]) => '  ' + name + ': ' + JSON.stringify(members) + ','), '}', '']
  return { http: output.join('\n'), descriptors: descriptors.join('\n') }
}

const header = `// Generated by tool/generate.mjs from the service contracts. Do not edit.
import { Http, segment, type HttpOptions } from './http.js'
import { checkClientMsgId } from './validate.js'
`
const { http, descriptors } = generate('Lark', files)
for (const [name, source] of [['lark.ts', header + '\n' + http], ['push.generated.ts', header.split('\n')[0] + '\n' + descriptors]]) {
  const file = new URL('../src/' + name, import.meta.url)
  if (process.argv.includes('--check')) {
    if (source !== readFileSync(file, 'utf8')) throw new Error('Stale ' + name + '. Run npm run generate')
  } else {
    writeFileSync(file, source)
  }
}
