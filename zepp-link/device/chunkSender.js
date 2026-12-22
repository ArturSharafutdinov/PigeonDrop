// Device half of the chunked transfer from the watch to the phone's Side Service: the part of PigeonDrop that
// any Zepp OS app with a Side Service can reuse. The protocol is specified in docs/zepp-link-protocol.md (at the
// repository root); this file is its watch side.
//
// A file is NOT sent as one message. Pushed as a single MessageBuilder call() a 60 s recording became ~60 BLE
// packets queued in one synchronous loop, which overran the BLE send queue and failed silently. It is sent
// instead as numbered chunks of CHUNK_BYTES with request(), one at a time: the phone's reply to each chunk is the
// flow control, and the reply to the last chunk carries the answer of whatever the phone forwarded the file to.
//
// Every chunk carries the device token (./device.js); a watch that is not paired sends nothing. The module keeps
// no queue and no UI: what to send, when, and what to show are the app's business (PigeonDrop's is
// PigeonDrop/utils/uploadQueue.js). The app also supplies the MessageBuilder (it owns the connection) and, if it
// wants to know that the exchange is alive, an `onActivity` callback.

import { openSync, readSync, closeSync, statSync, readFileSync, O_RDONLY } from '@zos/fs'
import { getDeviceToken, getServerUrl } from './device'

// Raw file bytes per chunk. MUST stay a multiple of 3: every chunk is then
// base64-encoded on its own without '=' padding, so the phone can join the
// strings into the base64 of the whole file without decoding anything.
export const CHUNK_BYTES = 15 * 1024
// A chunk that is not the last is acknowledged by the phone at once, so a phone that is there answers within
// seconds. The last chunk's reply carries the server's answer: the phone waits up to 30 s for the server
// (side/forward.js, SERVER_TIMEOUT_MS) before it answers "cannot reach it", so this wait must be longer than that.
export const CHUNK_TIMEOUT_MS = 30 * 1000
export const LAST_CHUNK_TIMEOUT_MS = 60 * 1000
export const CHUNK_RETRIES = 2 // extra attempts per chunk before the file is given up on
export const CHUNK_RETRY_DELAY_MS = 1000
// Before anything is sent the phone is asked whether it is there at all (a request any reply to satisfies), so that
// a Zepp app that does not answer is found in seconds, not after the first chunk's retries.
export const PING_TIMEOUT_MS = 10 * 1000
export const PING_RETRIES = 1

export const LINK_PHONE = 'phone'
export const LINK_SERVER = 'server'

function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

// A problem with one particular file. Marked so a caller can tell it from a transport/server failure.
export function fileError(message) {
  const err = new Error(message)
  err.local = true
  return err
}

// Which link broke, for the screen: 'phone' (the phone did not answer), 'server' (the phone could not reach the
// server), or undefined for anything else (the caller shows the technical reason).
export function linkKind(err) {
  return err && err.noPhone ? LINK_PHONE : err && err.noServer ? LINK_SERVER : undefined
}

function encode(bytes) {
  return Buffer.from(bytes).toString('base64')
}

// Chunk-by-chunk access to one file: read(index) returns that chunk
// base64-encoded, close() releases the file. Normally each slice is read straight
// from the file, so memory stays flat however long the file is. If the file
// cannot be opened that way, the whole file is read once and sliced instead - a
// recording is at most MAX_RECORDING_SECONDS long, so this is affordable, and it
// beats giving up on a file the watch can plainly read.
function openReader(path, size) {
  const fd = openSync({ path, flag: O_RDONLY })

  if (typeof fd === 'number' && fd >= 0) {
    return {
      read(index) {
        const expected = Math.min(CHUNK_BYTES, size - index * CHUNK_BYTES)
        const buffer = new ArrayBuffer(CHUNK_BYTES)
        const bytesRead = readSync({ fd, buffer, options: { offset: 0, length: CHUNK_BYTES, position: index * CHUNK_BYTES } })

        // A short read anywhere but the end would put '=' padding mid-stream and
        // corrupt the joined base64, so it is an error rather than something to send.
        if (bytesRead !== expected) {
          throw fileError('read ' + bytesRead + ' of ' + expected + ' bytes at chunk ' + index)
        }
        return encode(buffer.slice(0, bytesRead))
      },
      // The documented form is closeSync({ fd }). Passing the bare number does not
      // close the descriptor, and the device only has a handful of them: after a
      // few files openSync starts failing.
      close: () => closeSync({ fd }),
    }
  }

  const whole = readFileSync({ path })
  if (!whole || whole.byteLength !== size) {
    throw fileError('cannot open file (' + fd + ')')
  }
  return {
    read: (index) => encode(whole.slice(index * CHUNK_BYTES, Math.min(size, (index + 1) * CHUNK_BYTES))),
    close: () => {},
  }
}

// One request to the phone, retried a couple of times on transport errors (timeout, BLE blip). When the retries
// run out the error says the phone did not answer (`noPhone`): the phone is where the break is, not the server.
// `onActivity` (optional) is called before every attempt.
export function requestPhone(messageBuilder, message, timeoutMs, retriesLeft, onActivity) {
  if (onActivity) onActivity()
  return messageBuilder.request(message, { timeout: timeoutMs }).catch((err) => {
    if (retriesLeft <= 0) {
      const failure = err instanceof Error ? err : new Error(String(err))
      failure.noPhone = true
      throw failure
    }
    return delay(CHUNK_RETRY_DELAY_MS).then(() => requestPhone(messageBuilder, message, timeoutMs, retriesLeft - 1, onActivity))
  })
}

function requestChunk(messageBuilder, message, isLast, onActivity) {
  return requestPhone(messageBuilder, message, isLast ? LAST_CHUNK_TIMEOUT_MS : CHUNK_TIMEOUT_MS, CHUNK_RETRIES, onActivity)
}

// Is anybody there on the phone? Any reply is a yes (even an error: an older Side Service does not know `ping`);
// only silence is a no. Rejects with `noPhone`.
export function pingPhone(messageBuilder, onActivity) {
  return requestPhone(messageBuilder, { type: 'ping' }, PING_TIMEOUT_MS, PING_RETRIES, onActivity)
}

// Sends one file chunk by chunk.
//   options: { messageBuilder, fileName, path, onChunk(index, total), onActivity() }
//     path is the file's path as @zos/fs wants it (without the data:// prefix).
// Resolves with the phone's final reply, or { skip: true } for an empty file (nothing to send).
// Rejects on failure; the error has
//   .unpaired     the watch has no device token
//   .restart      the phone lost its partial copy of the upload
//   .local        the problem is with this file itself (it cannot be read, or the phone could not process it: `fileError`)
//   .unauthorized the server refused the device token
//   .rateLimited  the server asked the watch to slow down
//   .noPhone      the phone did not answer
//   .noServer     the phone answered that it cannot reach the server
export function sendFile({ messageBuilder, fileName, path, onChunk, onActivity }) {
  const deviceToken = getDeviceToken()
  if (!deviceToken) {
    const err = new Error('watch is not paired')
    err.unpaired = true
    return Promise.reject(err)
  }
  const serverUrl = getServerUrl() // null for the PigeonDrop server; a token without an address cannot exist for an own server

  let reader
  let size
  let total
  try {
    const info = statSync({ path })
    // Not the same as an empty file: a failed stat must never get a recording deleted.
    if (!info) throw fileError('cannot read file size')
    if (!info.size) return Promise.resolve({ skip: true })

    size = info.size
    total = Math.ceil(size / CHUNK_BYTES)
    reader = openReader(path, size)
  } catch (err) {
    return Promise.reject(err)
  }

  const uploadId = String(Date.now()) // identifies this attempt, so a stale partial upload is never mixed in

  const sendFrom = (index) => {
    let message
    try {
      message = { type: 'uploadChunk', fileName, uploadId, index, total, data: reader.read(index), deviceToken }
      // The phone sends to the PigeonDrop server unless told otherwise; a watch set up for the person's own server tells it.
      if (serverUrl !== null) message.serverUrl = serverUrl
    } catch (err) {
      return Promise.reject(err)
    }
    if (onChunk) onChunk(index, total)

    return requestChunk(messageBuilder, message, index === total - 1, onActivity).then((reply) => {
      if (!reply || reply.ok !== true) {
        const err = new Error((reply && reply.error) || 'phone rejected the chunk')
        err.restart = !!(reply && reply.restart)
        // The phone could not process this particular file: a problem of the file, not of the link.
        err.local = !!(reply && reply.fileError)
        // The server refused the device token: this watch is no longer paired.
        err.unauthorized = !!(reply && reply.unauthorized)
        // The server says this watch uploads too often: nothing is wrong with the file or the token.
        err.rateLimited = !!(reply && reply.rateLimited)
        // The phone is there but cannot reach the server (no internet, no answer in time, the server is down).
        err.noServer = !!(reply && reply.noServer)
        throw err
      }
      if (index < total - 1) return sendFrom(index + 1)
      if (reply.done !== true) throw new Error('server did not confirm')
      return reply
    })
  }

  return sendFrom(0).then(
    (reply) => {
      reader.close()
      return reply
    },
    (err) => {
      reader.close()
      throw err
    },
  )
}

// A phone that lost its partial copy (Side Service restarted) answers 'restart':
// start that file over, from chunk 0, under a new upload id, up to `restartsLeft` times.
export function sendFileWithRestart(options, restartsLeft) {
  return sendFile(options).catch((err) => {
    if (err && err.restart && restartsLeft > 0) return sendFileWithRestart(options, restartsLeft - 1)
    throw err
  })
}
