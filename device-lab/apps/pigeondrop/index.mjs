// What the lab needs to know about PigeonDrop.

import fs from 'node:fs'
import path from 'node:path'
import { createServer } from './server.mjs'
import { scenarios } from './scenarios.mjs'

const root = path.resolve(import.meta.dirname, '../../..')
// The app's files are modules without saying so in its package.json (the Zepp tools decide), which Node warns about.
const load = async (file) => (await import('data:text/javascript,' + encodeURIComponent(fs.readFileSync(path.join(root, file), 'utf8')))).default
const manifest = JSON.parse(fs.readFileSync(path.join(root, 'PigeonDrop/app.json'), 'utf8'))
const texts = { en: await load('PigeonDrop/i18n/en.js'), ru: await load('PigeonDrop/i18n/ru.js') }

export const app = {
  name: 'PigeonDrop',
  appId: manifest.app.appId,
  version: manifest.app.version.name,
  root,
  source: ['PigeonDrop', 'zepp-link'],
  project: 'PigeonDrop',
  configure: ['config.example.js', 'config.js'],
  languages: Object.keys(texts),
  // The project keeps everything within this distance from the centre of the 480 px design (CLAUDE.md, "Round display").
  safeRadius: 230,
  createServer,
  scenarios,

  // A text of the app, as its own t() makes it (PigeonDrop/i18n/index.js). Without `values` a text with placeholders is
  // cut at the first one, which is enough to recognise it on the screen.
  text(language, key, values) {
    const text = texts[language][key] ?? texts.en[key] ?? key
    if (!values) return text.split('{')[0]
    return text.replace(/\{(\w+)\}/g, (placeholder, name) => (name in values ? String(values[name]) : placeholder))
  },
}
