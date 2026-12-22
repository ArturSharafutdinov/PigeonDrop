// Phone half of the chunked transfer (the watch half is ../device/chunkSender.js; the protocol is specified in
// docs/zepp-link-protocol.md at the repository root).
//
// The watch sends a file as numbered chunks with request() and waits for the reply to each one: that wait is the
// flow control. Each chunk is a slice of the raw file whose length is a multiple of 3 bytes, so its base64 string
// stands alone and the strings simply concatenate into the base64 of the whole file.
//
// State is held in memory only: the Side Service has no dependable persistent storage or lifetime. If it is
// restarted mid-transfer, the next chunk is answered with { restart: true } and the watch starts that file over.
//
// createChunkAssembler() returns an object whose accept(message) decides what to do with one chunk:
//   { reply }     send this reply to the watch (a bad chunk, a lost transfer, or the acknowledgement of a chunk
//                 that is not the last)
//   { complete }  the last chunk arrived and everything is here: { fileName, base64, deviceToken } where `base64`
//                 is the base64 of the whole file. The app now does what it wants with it (convert, forward) and
//                 sends the reply to the last chunk itself.

const DEFAULT_TTL_MS = 10 * 60 * 1000 // abandoned partial transfers are dropped after this

export function createChunkAssembler(options) {
  const ttlMs = options && options.ttlMs ? options.ttlMs : DEFAULT_TTL_MS

  // fileName -> { uploadId, total, parts: string[], received, startedAt }
  let pending = {}

  function dropStale(now) {
    const names = Object.keys(pending)
    for (let i = 0; i < names.length; i++) {
      if (now - pending[names[i]].startedAt > ttlMs) {
        delete pending[names[i]]
      }
    }
  }

  // message: { fileName, uploadId, index, total, data, deviceToken }
  function accept(message) {
    const { fileName, uploadId, index, total, data, deviceToken } = message || {}

    const valid =
      typeof fileName === 'string' && fileName.length > 0 &&
      typeof uploadId === 'string' &&
      Number.isInteger(index) && Number.isInteger(total) &&
      total >= 1 && index >= 0 && index < total &&
      typeof data === 'string' && data.length > 0 &&
      typeof deviceToken === 'string' && deviceToken.length > 0
    if (!valid) {
      return { reply: { ok: false, error: 'bad chunk' } }
    }

    const now = Date.now()
    dropStale(now)

    let entry = pending[fileName]
    if (index === 0) {
      // A new attempt always starts at chunk 0 and replaces any earlier leftovers.
      entry = pending[fileName] = { uploadId: uploadId, total: total, parts: [], received: 0, startedAt: now }
    } else if (!entry || entry.uploadId !== uploadId || entry.total !== total) {
      // We lost this transfer (restart, TTL) - tell the watch to start it over.
      return { reply: { ok: false, restart: true, error: 'upload state lost' } }
    }

    if (entry.parts[index] === undefined) {
      entry.parts[index] = data
      entry.received++
    }

    if (index < total - 1) {
      return { reply: { ok: true, done: false, received: entry.received } }
    }

    // Last chunk: everything must be here before anything is forwarded.
    delete pending[fileName]
    if (entry.received !== total) {
      return { reply: { ok: false, restart: true, error: 'incomplete upload' } }
    }
    return { complete: { fileName: fileName, base64: entry.parts.join(''), deviceToken: deviceToken } }
  }

  // Test hook: simulates the Side Service being restarted (all chunks forgotten).
  function clear() {
    pending = {}
  }

  return { accept, clear }
}
