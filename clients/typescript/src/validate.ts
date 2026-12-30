const utf8 = new TextEncoder()

// Match chat.CheckClientMsgID: Go's len(string) counts UTF-8 bytes.
export function checkClientMsgId(id: string): void {
  if (typeof id !== 'string' || !id || id.length > 64 || /[\x00-\x20\x7f]/.test(id) || utf8.encode(id).length > 64) {
    throw new TypeError('Client message ID must be 1–64 UTF-8 bytes without ASCII spaces or control characters')
  }
}
