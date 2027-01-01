// What the Settings App (setting/index.js) says about the address and token the person typed. Kept apart from the
// screen because the screen is built from the Zepp app's own widgets and cannot be tried outside it; these are plain
// functions of the text, tested in test/settings-app.test.mjs. The rules are the ones the watch applies, from
// zepp-link/device/serverUrl.js, so what is accepted here is accepted there.
//
// Each function returns the key of a sentence in setting/i18n/*.po, or null when there is nothing to say (including when the
// field is empty: nobody is told off before they have typed).

import { normalizeServerUrl, isUsableToken } from '../../zepp-link/device/serverUrl'

const ADDRESS_PROBLEMS = {
  not_text: 'address_missing',
  empty: 'address_missing',
  too_long: 'address_too_long',
  bad_characters: 'address_bad_characters',
  no_scheme: 'address_no_scheme',
  not_https: 'address_not_https',
  has_query: 'address_has_query',
  has_fragment: 'address_has_fragment',
  has_credentials: 'address_has_credentials',
  bad_host: 'address_bad_host',
  bad_port: 'address_bad_port',
  bad_path: 'address_bad_path',
}

export function addressProblem(text) {
  if (typeof text !== 'string' || text.trim() === '') return null
  const checked = normalizeServerUrl(text)
  return checked.ok ? null : ADDRESS_PROBLEMS[checked.reason] || 'address_unusable'
}

export function tokenProblem(text) {
  if (typeof text !== 'string' || text.trim() === '') return null
  return isUsableToken(text.trim()) ? null : 'token_problem'
}

// What the form shows under the fields once both are valid: where to go next.
export function isReady(address, token) {
  return typeof address === 'string' && typeof token === 'string' && address.trim() !== '' && token.trim() !== '' && addressProblem(address) === null && tokenProblem(token) === null
}
