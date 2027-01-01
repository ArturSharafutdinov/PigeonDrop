# device-lab

Installs PigeonDrop on emulated watches, uses it as a person would and writes a report with screenshots.

```bash
npm ci && npm run setup    # once, about 1.1 GB, Windows only for now
npm run lab                # all models and scenarios
npm test                   # the lab's own tests, no emulator needed
```

How it works, how to read the report and how to add scenarios, models and platforms: [`docs/device-lab.md`](../docs/device-lab.md).

The emulator and the images of the watches are Zepp's. They are downloaded from Zepp's server to `~/.cache/device-lab` and are not part of this repository.
