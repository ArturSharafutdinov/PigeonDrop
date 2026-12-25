// Phone half of pairing the watch with a user's account (the watch half is page/pair.js).
//
// The watch cannot reach the server by itself: it asks the phone (Side Service) over BLE, and the phone calls
// the server. Pairing follows RFC 8628: startPairing() gets a device code (the watch's secret) and a short user
// code with the address to show as a QR code; pollPairing() asks whether the person has approved it yet and, once,
// hands over the device token. Both return a Promise of the reply the watch receives. A reply is always
// { ok: true, ... } or { ok: false, code, error }, and a transport failure is { ok: false, noServer: true, error } with
// no code: the phone could not reach the server, which the watch tells apart from a phone that does not answer at all.
// Endpoint details are in docs/api.md.

import { withTimeout } from '../../zepp-link/side/timeout'

// Shorter than the watch's own wait for these requests (REQUEST_TIMEOUT in page/pair.js), so that "cannot reach
// the server" comes back as an answer and is not mistaken for a phone that is not there.
const SERVER_TIMEOUT_MS = 10 * 1000

function post(url, body) {
  return withTimeout(
    fetch({
      url: url,
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
    SERVER_TIMEOUT_MS,
  ).then((res) => (typeof res.body === 'string' ? JSON.parse(res.body) : res.body))
}

// The server's own error shape is { ok: false, code, error }; anything else is not an answer we understand.
function failure(data) {
  if (data && data.ok === false) {
    return { ok: false, code: typeof data.code === 'string' ? data.code : undefined, error: String(data.error || 'rejected') }
  }
  return { ok: false, error: 'unexpected answer from the server' }
}

// No connection, no answer in time, or an answer that is not JSON at all (a gateway's error page).
function transportFailure(err) {
  return { ok: false, noServer: true, error: 'server: ' + String((err && err.message) || err) }
}

// message: { clientName }
export function startPairing(message, baseUrl) {
  const clientName = message && typeof message.clientName === 'string' ? message.clientName.slice(0, 64) : undefined
  return post(baseUrl + '/v1/device/code', clientName ? { clientName: clientName } : {}).then((data) => {
    if (data && typeof data.deviceCode === 'string' && typeof data.userCode === 'string' && typeof data.verificationUriComplete === 'string') {
      return {
        ok: true,
        deviceCode: data.deviceCode,
        userCode: data.userCode,
        verificationUriComplete: data.verificationUriComplete,
        expiresIn: data.expiresIn,
        interval: data.interval,
      }
    }
    return failure(data)
  }, transportFailure)
}

// An envelope for the watch, as the server relays it (docs/api.md): encrypted for the watch, which opens it. The phone
// only checks that it has the shape and passes it on; it does not log it or look inside.
function isEnvelope(e) {
  return !!e && typeof e === 'object' && typeof e.v === 'number' && typeof e.ct === 'string' && typeof e.tag === 'string' && e.ct.length <= 2000 && e.tag.length <= 200
}

// message: { deviceCode }
export function pollPairing(message, baseUrl) {
  if (!message || typeof message.deviceCode !== 'string' || message.deviceCode.length === 0) {
    return Promise.resolve({ ok: false, error: 'bad request' })
  }
  return post(baseUrl + '/v1/device/token', { deviceCode: message.deviceCode }).then((data) => {
    if (data && data.status === 'pending') {
      return { ok: true, status: 'pending', interval: data.interval }
    }
    if (data && data.status === 'approved' && typeof data.deviceToken === 'string' && data.deviceToken.length > 0) {
      return { ok: true, status: 'approved', deviceToken: data.deviceToken, deviceId: data.deviceId }
    }
    if (data && data.status === 'relayed' && isEnvelope(data.envelope)) {
      return { ok: true, status: 'relayed', envelope: { v: data.envelope.v, ct: data.envelope.ct, tag: data.envelope.tag } }
    }
    return failure(data)
  }, transportFailure)
}
