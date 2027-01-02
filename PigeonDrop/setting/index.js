// The settings of PigeonDrop in the Zepp app on the phone (the Zepp OS "Settings App"): the server the person runs
// themselves ("Personal Server"). They enter its address and press Connect, which signs them in on that server, or paste
// a setup link from its page; a server without such a page needs a token typed in (./connect.js). The values stay in the
// Zepp app's `settingsStorage` and go nowhere but to that server. The watch asks the phone for them when the person presses
// Settings > Connection > Personal Server (app-side/serverConfig.js) and asks the person to confirm them on its screen.
//
// The texts are in ./i18n/*.po, the way the official samples translate a Settings App. Whose language it follows, the
// phone's or the watch's, is not documented and has not been tried. The checks of the typed values are in ./problems.js.

import { gettext } from 'i18n'
import { addressProblem, tokenProblem, isReady } from './problems'
import { enterServer, signIn } from './connect'

const HINT = { fontSize: '13px', color: '#666666', marginBottom: '14px' }
const PROBLEM = { fontSize: '13px', color: '#d93025', marginBottom: '14px' }

AppSettingsPage({
  build(props) {
    const read = (key) => props.settingsStorage.getItem(key) || ''
    const address = read('serverUrl')
    const token = read('serverToken')

    const children = [
      Text({ bold: true, style: { fontSize: '20px', marginBottom: '8px' } }, gettext('title')),
      Text({ paragraph: true, style: HINT }, gettext('intro')),
      TextInput({
        label: gettext('address_label'),
        placeholder: 'https://my-server.example',
        value: address,
        onChange: (text) => enterServer(props.settingsStorage, text),
      }),
    ]
    const addressText = addressProblem(address)
    if (addressText) children.push(Text({ paragraph: true, style: PROBLEM }, gettext(addressText)))

    const linked = read('setupCode') !== ''
    const auth = signIn(props.settingsStorage, address, {
      label: gettext('connect'),
      connected: gettext('connected'),
      notConnected: gettext('not_connected'),
      failed: gettext('connect_failed'),
    })
    if (auth && !linked) children.push(Auth(auth))

    children.push(
      TextInput({ label: gettext('token_label'), settingsKey: 'serverToken' }),
      Text({ paragraph: true, style: HINT }, gettext('token_hint')),
    )
    const tokenText = tokenProblem(token)
    if (tokenText) children.push(Text({ paragraph: true, style: PROBLEM }, gettext(tokenText)))

    children.push(
      Text(
        { paragraph: true, style: { fontSize: '14px', marginTop: '8px' } },
        gettext(linked || isReady(address, token) ? 'ready' : 'not_ready'),
      ),
    )

    return View({ style: { padding: '16px 20px' } }, children)
  },
})
