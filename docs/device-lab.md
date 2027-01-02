# Device lab

The lab installs the app on emulated watches, uses it the way a person does, and writes a report. It is the step between the unit tests (stubs, seconds) and a real watch (a person, minutes): nobody should be asked to try a build on their wrist that the lab has not passed.

```bash
cd device-lab
npm ci
npm run setup             # once: the emulator and the images of the watches, about 1.1 GB
npm run lab               # every model, every scenario: out/<time>/index.html and report.json
node lab.mjs run --set quick --scenarios no-server    # a part, while working on something
node lab.mjs list         # models and scenarios
```

Exit status of a run: **0** everything passed, **1** the app failed a check, **2** the lab could not do its work. Setup and runs work on **Windows** only for now (the emulator of the Linux simulator has not been tried). Nothing is installed outside `~/.cache/device-lab` (`DEVICE_LAB_CACHE` moves it), no Zepp account is needed, and every request of the app goes to the stand-in server: a run never touches a real one.

## What it is made of

| Part | What it does |
|---|---|
| The watch | Zepp's own system image for the model, in the QEMU that comes with the Zepp OS Simulator. The app is the package `zeus build` makes. |
| The phone (`platforms/zepp/phone.mjs`) | Runs the app's real Side Service and speaks the Zepp app's side of the Bluetooth protocol, over the socket the emulator offers in its place. |
| The server (`apps/pigeondrop/server.mjs`) | A stand-in that keeps to [`api.md`](api.md) and fails on request: no connection, a revoked pairing, a full storage. |
| The scenarios (`apps/pigeondrop/scenarios.mjs`) | What a person does and what must come of it. They name texts by their keys in `PigeonDrop/i18n`, so one scenario serves every language and screen. |
| The core (`core/`) | Runs the scenarios on several watches at once and writes the report. Knows nothing about Zepp OS or PigeonDrop. |

The app is built three times. `lab` has two thin layers put in by the build (`platforms/zepp/shims/`): one reports what is put on the screen, one is a recorder and player in place of the microphone and speaker the emulator does not have. `no-microphone` has the real recorder, which cannot work there. `production` is the release package with nothing added; a scenario checks that it looks the same as the one under test. The server address is the one in `config.example.js`, never the one in your `config.js`.

Every screenshot is also checked for bright pixels further than 230 px from the centre of the 480 px layout, where a round display cuts them off.

## The report

`report.json` is for programs and agents, `index.html` shows the same with the screenshots.

- `summary.status`: `pass`, `fail` (the app) or `error` (the lab). Something that could not be checked never counts as passed.
- `complete`: `false` when only some models, languages or scenarios were asked for.
- `findings`: one entry for each thing that is wrong, with the steps, what was expected, and every model and language it was seen on with the actual value, a screenshot and a log. `id` is made of the scenario and the check, so it is the same in the next run: a fix is done when the id is gone from a complete run.
- `app.commit`, `app.modified`, `app.sourceHash`: what was tested.
- `notCovered`: what the lab cannot tell.
- `runs`: every scenario with its checks. `attempt` above 1 means the lab had to start a new watch.

A failed check is never repeated until it passes. Only errors of the lab are (up to three attempts, each on a new watch, with the reasons in `retries`). That includes a failure on a watch whose emulator broke: its network code, which stands in for Bluetooth, failed in 4 of 171 runs of a scenario. The signs that count are listed in `fault()` in `platforms/zepp/index.mjs`; an app that hangs is not one of them.

## The cycle

1. Change the app. Run the unit tests, then the lab.
2. Exit status 1: take a finding, reproduce it with `--scenarios` and `--models`, fix it, add a unit test when the cause can be tested there.
3. Run everything again. Exit status 0 on a complete run is the condition for asking a person to try the build on a watch.
4. What a person finds on a watch becomes a scenario if the emulator can show it, and an entry in [`troubleshooting.md`](troubleshooting.md) or the Zepp OS gotchas if it cannot.

## What it cannot tell

Microphone and speaker, real Bluetooth, the screen going dark and the system closing the app, battery, memory pressure, the speed of the real processor, vibration, the settings form in the Zepp app. Zepp has no image for some models: the Active 3 Premium, Cheetah 2 Pro, Cheetah 2 Ultra, Balance 3 and Balance Ultra; the last two are the only ones with five keys.

No scenario yet, though the lab could show it: confirming a Personal Server and sending to it, the long press of the shortcut key, a recording the server refuses as too large, too many uploads in an hour.

## Adding a scenario

Add an entry to `apps/pigeondrop/scenarios.mjs`. `s.press('main.record')` presses the button with that text, `s.expectText('main.sent')` waits for a text, `s.shot('name')` takes a picture and checks the edge, `s.check(id, ok, { expected, actual })` is anything else, `s.must` is a check that ends the scenario. Do not put values into a check's id. Use `languages: 'all'` when the scenario shows screens the others do not.

## Adding a model

Add it to `platforms/zepp/models.json`. The list of images is the one the simulator downloads; `deviceSources` are in the documentation's device list.

## Adding a platform

A platform is a folder in `platforms/` whose `index.mjs` exports `platform`, and a line in `lab.mjs`. The core needs:

- `name`, `title`, `models` (`id`, `name`, `screen`, `keys`, `quick`), `notCovered`, `withoutImage`;
- `missing(models)` and `setup(models, log)` for what has to be downloaded;
- `build(app, out, log)`, which returns `{ packages, sourceHash }`;
- `createWatch({ model, packages, appId, logFile })`, a watch with `grid` and the methods `start`, `stop`, `reset({ variant, language })`, `openApp`, `closeApp`, `connectPhone({ fetch })`, `disconnectPhone`, `tap(x, y)`, `pressKey(name)`, `back`, `screenshot`, `screen`, `reports(type)`, `lines`, `errors`, `fault`.

`test/core.test.mjs` has the smallest one. The scenarios stay as they are as long as the app on the new platform shows the same texts; what differs (`needsKey`, for example) is a property of the scenario.

## How the emulator is driven

None of this is documented by Zepp; it was read out of the simulator (version 2.1.4) and may change with it. The versions in `models.json` are pinned with their checksums for that reason.

- The watch listens on port 7833. `GET /` answers once it has booted. A WebSocket on `/SIMULATOR` takes JSON commands: `Project` (install, remove), `OpenProject`, `Config` (`vcfg_language` and others). A WebSocket with the subprotocol `HMSDK` is the Bluetooth link.
- Touches, keys and screenshots go through QEMU's control protocol (QMP). The mouse is relative: each touch starts from the top left corner.
- QEMU runs with `-icount shift=3,align=on`. Without it a watch that gets less than a full processor core misses its own deadlines: a page change takes 5 seconds instead of 0.7 and the app's timers hardly run. That looks like a broken app. Two emulators on one core showed it at once without the option and not at all with it.
- QEMU's snapshots crash with these images, so a clean state is made by removing the app, which also removes its files.
