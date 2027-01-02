// A stand-in for the PigeonDrop server: the part of docs/api.md the phone uses, in memory, with the failures a
// scenario asks for. The phone's fetch() is given `server.fetch`, so no request leaves this process.

export function createServer() {
  const server = {
    token: 'pdd_' + 'x'.repeat(43),
    userCode: 'BCDF-GHJK',
    approved: false, // the person has confirmed the pairing
    offline: false, // the phone has no connection
    revoked: false, // the pairing was revoked
    storage: 'ok',
    settings: {}, // what the person entered in the Zepp app's settings
    exchange: 'expired', // what a setup link's code gets: 'expired', 'ok', 'proxy' (a 502 page) or 'hang' (no answer)
    exchanges: [], // { url, data } of each exchange
    calls: [], // 'POST /v1/messages', ...
    messages: new Map(), // messageId -> the audio file
    repeats: 0,

    async fetch({ url, method = 'GET', headers = {}, body }) {
      const { pathname, origin } = new URL(url)
      server.calls.push(`${method} ${pathname}`)
      if (server.offline) throw new Error('offline')
      const data = body ? JSON.parse(body) : {}
      const answer = (status, content) => ({ status, body: JSON.stringify(content) })
      const refuse = (status, code) => answer(status, { ok: false, code, error: code })

      switch (`${method} ${pathname}`) {
        case 'GET /healthz':
          return answer(200, { ok: true })
        case 'POST /v1/device/code':
          return answer(200, {
            deviceCode: 'd'.repeat(43),
            userCode: server.userCode,
            verificationUri: `${origin}/pair`,
            verificationUriComplete: `${origin}/pair?code=${server.userCode}`,
            expiresIn: 600,
            interval: 1,
          })
        case 'POST /v1/device/token':
          if (data.deviceCode !== 'd'.repeat(43)) return refuse(400, 'invalid_device_code')
          if (!server.approved) return answer(200, { status: 'pending', interval: 1 })
          return answer(200, { status: 'approved', deviceToken: server.token, deviceId: 'device-1' })
        case 'POST /v1/messages': {
          if (server.revoked || headers.Authorization !== `Bearer ${server.token}`) return refuse(401, 'unauthorized')
          if (!data.messageId || !data.audio) return refuse(400, 'invalid_request')
          const audio = Buffer.from(data.audio, 'base64')
          const duplicate = server.messages.has(data.messageId)
          if (duplicate) server.repeats++
          else server.messages.set(data.messageId, audio)
          return answer(200, {
            ...{ ok: true, id: String(server.messages.size), messageId: data.messageId, bytesReceived: audio.length },
            ...{ duplicate, receivedAt: new Date().toISOString(), pruned: 0 },
            storage: { state: server.storage, usedBytes: audio.length, limitBytes: 100 * 1024 * 1024 },
          })
        }
        case 'POST /connect/token':
          server.exchanges.push({ url, data })
          if (server.exchange === 'hang') return new Promise(() => {})
          if (server.exchange === 'proxy') return { status: 502, body: '<html>Bad gateway</html>' }
          if (server.exchange === 'expired') return answer(400, { error: 'invalid_grant' })
          return answer(200, { access_token: 'own_' + 'y'.repeat(40), token_type: 'Bearer' })
        default:
          return refuse(404, 'not_found')
      }
    },
  }
  return server
}
