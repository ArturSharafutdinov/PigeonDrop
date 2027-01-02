// "Personal Server" (page/connection.js): the phone's half of taking over what the person entered in the Settings
// App (setting/index.js) in the Zepp app. The Settings App keeps the address and the token in `settingsStorage`; the
// watch asks for them with `getServerConfig` when the person presses the button, and keeps its own copy (zepp-link/device/device.js)
// once they have confirmed it on the watch's screen. The phone does not push anything and keeps nothing else.
//
// Reply, always an object: { ok: true, configured: false }              nothing has been entered (both fields empty)
//                          { ok: true, configured: true, serverUrl, token }   both usable; serverUrl in its normal form
//                          { ok: false, code: 'invalid_url' | 'invalid_token', error }   something is entered but not usable
//                          { ok: false, code: 'link_expired' | 'no_server', error }   a setup link could not be used
// A pasted setup link holds a one-time code. It is exchanged for the token here, and the token is stored before the
// watch gets it, so that a reply lost on the way back does not lose it.
// The watch checks the reply again before it believes it (page/connection.js).

import { normalizeServerUrl, isUsableToken } from '../../zepp-link/device/serverUrl'
import { withTimeout } from '../../zepp-link/side/timeout'

// Shorter than the watch's wait (REQUEST_TIMEOUT in page/connection.js).
const EXCHANGE_TIMEOUT_MS = 10 * 1000

// `settings` is the Side Service's global for the Settings App's storage. A phone where it is missing or throws has
// nothing entered, as far as the watch can tell.
function read(key) {
  try {
    const value = settings.settingsStorage.getItem(key)
    return typeof value === 'string' ? value.trim() : ''
  } catch (e) {
    return ''
  }
}

export function getServerConfig() {
  const address = read('serverUrl')
  const token = read('serverToken')
  if (address === '' && token === '') return { ok: true, configured: false }

  const checked = normalizeServerUrl(address)
  if (!checked.ok) return { ok: false, code: 'invalid_url', error: 'address: ' + checked.reason }
  const code = read('setupCode')
  if (token === '' && code !== '') return exchange(checked.url, code)
  if (!isUsableToken(token)) return { ok: false, code: 'invalid_token', error: 'token is missing or not usable' }
  return { ok: true, configured: true, serverUrl: checked.url, token }
}

function exchange(url, code) {
  return withTimeout(
    fetch({
      url: url + '/connect/token',
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ grant_type: 'setup_code', code: code }),
    }),
    EXCHANGE_TIMEOUT_MS,
  )
    .then((res) => {
      // Only the server's own "no" means that the link is used up: after a failure of the server it may still be good.
      if (res.status !== 200 && res.status !== 400) throw new Error('server: HTTP ' + res.status)
      return typeof res.body === 'string' ? JSON.parse(res.body) : res.body
    })
    .then(
      (data) => {
        const token = data && typeof data.access_token === 'string' ? data.access_token : ''
        if (!isUsableToken(token)) return { ok: false, code: 'link_expired', error: 'the server did not take the link' }
        // The person may have entered another server meanwhile; this token is not for that one.
        if (read('setupCode') !== code) return { ok: false, code: 'link_expired', error: 'the settings were changed' }
        settings.settingsStorage.setItem('serverToken', token)
        settings.settingsStorage.setItem('setupCode', '')
        return { ok: true, configured: true, serverUrl: url, token }
      },
      (err) => ({ ok: false, code: 'no_server', error: String((err && err.message) || err) }),
    )
}
