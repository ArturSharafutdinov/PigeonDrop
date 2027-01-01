// The settings of PigeonDrop in the Zepp app on the phone (the Zepp OS "Settings App"): the address and the access
// token of a server the person runs themselves ("Personal Server"). The values stay in the Zepp app's
// `settingsStorage`; nothing is sent anywhere from here. The watch asks the phone for them when the person presses
// Settings > Connection > Personal Server (app-side/serverConfig.js) and asks the person to confirm them on its screen.
//
// The texts are in ./i18n/*.po, the way the official samples translate a Settings App. Whose language it follows, the
// phone's or the watch's, is not documented and has not been tried. The checks of the typed values are in ./problems.js.

import { gettext } from 'i18n'
import { addressProblem, tokenProblem, isReady } from './problems'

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
      TextInput({ label: gettext('address_label'), placeholder: 'https://my-server.example', settingsKey: 'serverUrl' }),
    ]
    const addressText = addressProblem(address)
    if (addressText) children.push(Text({ paragraph: true, style: PROBLEM }, gettext(addressText)))

    children.push(
      TextInput({ label: gettext('token_label'), settingsKey: 'serverToken' }),
      Text({ paragraph: true, style: HINT }, gettext('token_hint')),
    )
    const tokenText = tokenProblem(token)
    if (tokenText) children.push(Text({ paragraph: true, style: PROBLEM }, gettext(tokenText)))

    children.push(
      Text(
        { paragraph: true, style: { fontSize: '14px', marginTop: '8px' } },
        gettext(isReady(address, token) ? 'ready' : 'not_ready'),
      ),
    )

    return View({ style: { padding: '16px 20px' } }, children)
  },
})
