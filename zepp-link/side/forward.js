// One call from the phone to a server, with the deadline and the reading of the answer that every app needs
// (the watch half of the same contract is ../device/chunkSender.js; see docs/zepp-link-protocol.md).
//
// callServer() resolves with either
//   { ok: true, status, data }    the server answered with something that is JSON; the app judges `data` itself
//   { ok: false, ...flags }       a failure the watch must tell apart, as the reply for the watch:
//        unauthorized: true   HTTP 401 or the server's own code mapped to it: the device token is not accepted
//        fileError: true      HTTP 413 or a mapped code: this file will never be accepted
//        rateLimited: true    HTTP 429 or a mapped code: later is fine
//        noServer: true       502/503/504 from the proxy in front of the server, no connection, or no answer in time
//        (no flag)            the answer was not JSON
// Statuses are checked before the body is read: a proxy's own error page is not JSON. `codes` maps the server's own
// error codes (`data.code`) to one of the flags above, because every app's server has its own: for example
// { unauthorized: 'unauthorized', payload_too_large: 'fileError', too_many_attempts: 'rateLimited' }.
//
// The deadline (timeoutMs) MUST be shorter than the watch's wait for the reply that carries the answer
// (LAST_CHUNK_TIMEOUT_MS in ../device/chunkSender.js), or "cannot reach the server" arrives after the watch has
// given up and is taken for a dead phone.

import { withTimeout } from './timeout'

export const SERVER_TIMEOUT_MS = 30 * 1000

function parseBody(res) {
  return typeof res.body === 'string' ? JSON.parse(res.body) : res.body
}

const FAILURES = {
  unauthorized: { ok: false, unauthorized: true, error: 'server: device is not paired' },
  fileError: { ok: false, fileError: true, error: 'server: recording too large' },
  rateLimited: { ok: false, rateLimited: true, error: 'server: too many uploads' },
}

// request: { url, method, headers, body } as the Side Service's fetch() takes it.
export function callServer(request, options) {
  const timeoutMs = options && options.timeoutMs ? options.timeoutMs : SERVER_TIMEOUT_MS
  const codes = (options && options.codes) || {}

  return withTimeout(fetch(request), timeoutMs)
    .then((res) => {
      if (res.status === 401) return FAILURES.unauthorized
      if (res.status === 413) return FAILURES.fileError
      if (res.status === 429) return FAILURES.rateLimited
      // The proxy in front of the server answers when the server behind it is down (a restart, a deploy).
      if (res.status === 502 || res.status === 503 || res.status === 504) {
        return { ok: false, noServer: true, error: 'server: HTTP ' + res.status }
      }
      let data
      try {
        data = parseBody(res)
      } catch (e) {
        return { ok: false, error: 'server: HTTP ' + res.status + ', not JSON' }
      }
      const flag = data && typeof data.code === 'string' && Object.prototype.hasOwnProperty.call(codes, data.code) ? codes[data.code] : null
      if (flag && FAILURES[flag]) return FAILURES[flag]
      return { ok: true, status: res.status, data: data }
    })
    // Only the request itself can end up here: no connection, or no answer in time.
    .catch((err) => ({ ok: false, noServer: true, error: 'server: ' + String((err && err.message) || err) }))
}
