// The Side Service's request router: everything the watch asks of the phone is a MessageBuilder request() with a
// `type`, answered with response({ data }). serveRequests() listens, calls the handler registered for the type, and
// turns what it returns into the reply. Handlers return a Promise of the reply object; a handler that rejects (or
// throws) is answered { ok: false, error } and logged. `ping` is built in: any reply at all tells the watch that
// the phone is there (../device/chunkSender.js, pingPhone). An unknown type is answered
// { ok: false, error: 'unknown request type: <type>' }. See docs/zepp-link-protocol.md.
//
// Side Service console output is never visible on the phone, so a reply is the only way to report anything.

export function serveRequests(messageBuilder, handlers) {
  messageBuilder.listen(() => {})

  messageBuilder.on('request', ({ request, response }) => {
    const payload = messageBuilder.buf2Json(request.payload)
    const { type } = payload

    const reply = (promise) =>
      promise.then((data) => response({ data })).catch((err) => {
        console.log('request failed:', type, err)
        response({ data: { ok: false, error: String(err) } })
      })

    if (type === 'ping') {
      reply(Promise.resolve({ ok: true }))
    } else if (Object.prototype.hasOwnProperty.call(handlers, type)) {
      let result
      try {
        result = handlers[type](payload)
      } catch (err) {
        result = Promise.reject(err)
      }
      reply(result)
    } else {
      reply(Promise.reject('unknown request type: ' + type))
    }
  })
}
