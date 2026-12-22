// PigeonDrop's half of the recording upload on the phone: what to do with the recording once the chunks are all here.
// The chunk protocol itself (numbered chunks, one reply per chunk as the flow control, restart when the phone lost its
// copy) is the reusable part and lives in zepp-link/side/chunks.js; how a call to the server is made and its
// failures are told apart lives in zepp-link/side/forward.js. The watch half is utils/uploadQueue.js. The spec is
// docs/zepp-link-protocol.md.
//
// That file is Zepp's private recording format. Once it is complete it is wrapped
// into a standard Ogg/Opus file (../utils/oggOpus.js, no re-encoding) before
// being sent, so that every server receives something ordinary tools can play.
//
// The server knows whose recording it is from the device token the watch got when it
// was paired. The watch sends the token with its chunks; this module keeps none of it
// (it has no dependable storage) and presents it as `Authorization: Bearer` with the
// final request, POST /v1/messages { messageId, audio: base64 } (docs/api.md). A token
// the server refuses is reported as `unauthorized` so the watch can forget it. A server that cannot be reached
// (no internet on the phone, no answer in time, or a gateway error because the server behind the proxy is down) is
// reported as `noServer`, so the watch can say that, and not "no answer from the phone". Other answers the watch
// must tell apart: `fileError` (413, the recording is over the size limit and no retry will change that),
// `rateLimited` (429, this watch uploads too often; later is fine), and on success `storage`, how full the
// account is, which the watch turns into a warning (utils/storageState.js).

import { zeppToOggOpus } from '../utils/oggOpus'
import { base64ToBytes, bytesToBase64 } from '../../zepp-link/side/base64'
import { createChunkAssembler } from '../../zepp-link/side/chunks'
import { callServer, SERVER_TIMEOUT_MS } from '../../zepp-link/side/forward'

const assembler = createChunkAssembler()

// PigeonDrop server's own error codes, and what the watch should be told for each.
const SERVER_CODES = { unauthorized: 'unauthorized', payload_too_large: 'fileError', too_many_attempts: 'rateLimited' }

// Test hook: simulates the Side Service being restarted (all chunks forgotten).
export function clearPendingUploads() {
  assembler.clear()
}

function forwardToServer(fileName, audio, baseUrl, deviceToken) {
  return callServer(
    {
      url: baseUrl + '/v1/messages',
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + deviceToken },
      body: JSON.stringify({ messageId: fileName, audio: audio }),
    },
    { timeoutMs: SERVER_TIMEOUT_MS, codes: SERVER_CODES },
  ).then((result) => {
    if (!result.ok) return result
    const data = result.data
    // fetch() resolves for any HTTP status, so the server's own { ok } flag is
    // what says whether the recording was really accepted.
    if (!data || data.ok !== true) {
      return { ok: false, error: 'server: ' + ((data && data.error) || 'rejected') }
    }
    return { ok: true, done: true, bytesReceived: data.bytesReceived, id: data.id, duplicate: data.duplicate, storage: data.storage }
  })
}

// message: { fileName, uploadId, index, total, data, deviceToken }
// Returns a Promise of the reply object the watch will receive.
export function handleUploadChunk(message, serverUrl) {
  const step = assembler.accept(message)
  if (step.reply) return Promise.resolve(step.reply)

  // A recording that can't be wrapped is the file's own problem, not the phone's
  // or the server's: the reply says so (fileError), and the watch skips that file
  // instead of stopping the whole queue on it.
  const { fileName, base64, deviceToken } = step.complete
  let audio
  try {
    const packed = zeppToOggOpus(base64ToBytes(base64))
    if (packed.droppedBytes > 0) {
      console.log('recording', fileName, 'ended with', packed.droppedBytes, 'unusable bytes, trimmed')
    }
    audio = bytesToBase64(packed.ogg)
  } catch (err) {
    return Promise.resolve({ ok: false, fileError: true, error: 'cannot pack recording: ' + String((err && err.message) || err) })
  }
  return forwardToServer(fileName, audio, serverUrl, deviceToken)
}
