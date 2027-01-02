# Publishing the watch app in the Zepp store

What it takes to put PigeonDrop into the app store of the Zepp app, and where the app stands against each requirement. The rules were read on 2027-01-01 in Zepp's documentation repository (`zepp-health/zeppos-docs`, commit `708bcab`): [How to submit an App](https://docs.zepp.com/docs/distribute/), [App Review Guidelines](https://docs.zepp.com/docs/distribute/review-guidelines/), [Become a Zepp OS Developer](https://docs.zepp.com/docs/guides/become-developer/), [FAQ about app icon](https://docs.zepp.com/docs/guides/faq/icon-faq/). Read them again before a submission: they change. Nothing has been submitted yet, so how a review goes in practice is not known.

## The process

1. **Account.** A free individual developer account in the [Zepp Developer Console](https://console.zepp.com/), with the same Zepp account as the Zepp app. An account made through Apple, Google or WeChat needs an email and a password for `zeus login` and the simulator. The nickname (*Account Center → Account Information*) is the developer name the store shows.
2. **Register the app** (*Create App*). The console assigns the `appId`; it has to be the one in `PigeonDrop/app.json`, or the package is refused.
3. **Build** the release package with the real `config.js`: `zeus build` leaves a `.zab` in `PigeonDrop/dist/`.
4. **Fill in the release form**: countries, service category (*Normal*), app category, the package (the watches and the version are read from it), languages with their texts and screenshots, the store icon, the privacy statement, the permissions, the SDKs used.
5. **Submit for Approval.** Zepp says a review generally takes 1 to 5 working days. After a refusal the reason is in the console: fix it and use *Edit*. An update of a published app is *Version Upgrade*, with a higher `version.code`.

Free apps can be published by an individual anywhere. The store's own paid channel is open only to companies registered in mainland China.

## Requirements and where the app stands

| Requirement | State |
|---|---|
| The `appId` is registered in the console under the publisher's account | **To check by the publisher.** `app.json` has 21342 |
| One app name everywhere, no "Zepp" or "Amazfit" in app or developer names | Done; `test/store-readiness.test.mjs` checks it |
| `defaultLanguage` is `en-US`; every offered language is complete | Done for English and Russian: watch, form in the Zepp app, manifest |
| Works on every watch it is offered to | The package covers all round watches with API level 4.0 or newer. Those with four or five keys have no shortcut key, so the page has Record and Stop buttons. **Tried only on the Amazfit Active 2 (Round), and not yet with these buttons** |
| No blank screens, nothing unfinished | Recording and playing work without an account. Sending needs an account, and accounts are by invitation until `REGISTRATION=open` is set, which waits for the published privacy statement (encryption and email are on since 2027-01-02): see [ADR 0010](adr/0010-public-accounts-and-data-protection.md) |
| Watch icon: a full circle with a transparent margin | Done: 248 × 248 px, a 240 px circle; `zeus` scales it to 124 px |
| Store icon: 240 × 240 px PNG, a circle, transparent outside | Done: [`store/icon-240.png`](store/icon-240.png) |
| Screenshots: 360 × 360 px PNG of the real interface, transparent outside the circle, three or more, in the language of the listing | Done for the current version: four in English and four in Russian in [`store/screenshots/`](store/screenshots), from the Active 2 (Round) in the device lab. To be made again for the version that is submitted |
| Name, short and full description in each language, with a working support email | Written: [English](store/listing.en.md), [Russian](store/listing.ru.md), with `support@siftworks.org`, which is forwarded to the operator |
| Privacy statement: what is collected, how it is used, who gets it | Written from the code: [English](store/privacy.en.md), [Russian](store/privacy.ru.md). **The operator's name and the date are missing**, and it has not been checked by a lawyer |
| Only the needed permissions | Done: the microphone only |
| No secrets in the package, HTTPS only | Done. The package does contain `SERVER_URL`, which is public by nature |
| External AI or model services are named | Done in the description: recognition runs on the PigeonDrop server, with the model credited |

Zepp offers a checker for these rules, `pre_publish_check.mjs` in [`zepp-health/zeppos-skills`](https://github.com/zepp-health/zeppos-skills). It has not been run.

## The listing and the privacy statement

The privacy statement has two blanks left: `{{OPERATOR}}` and `{{DATE}}`. The other details describe the public PigeonDrop server as it was on 2027-01-02: hosting at Contabo in its region "EU" (its panel names no country; Contabo's site says Germany, the route from the server points to Lauterbourg in France, so the statement says "the European Union"), backups at Backblaze in `eu-central-003`, letters through Resend, and Docker's log limit of 3 files of 10 MB for each container. Whoever changes one of them changes the statement too. What the form says about the length of the texts is not in Zepp's documentation; they may have to be shortened.

The statement was written from the code on 2027-01-01. A change to what the server stores, logs or sends on has to change it too, in both languages. It has **not been checked by a lawyer**.

The texts promise things that are true only when the server is set up for them. Before they are published:

- `ENCRYPTION_KEY` is set, what was stored before is encrypted too, and `pigeondrop encryption check` can read everything ([deployment.md](deployment.md), step 12). Done on 2027-01-02.
- What is deleted is gone from the backups within 30 days ([tools/backup](../tools/backup/README.md)). Set up on 2027-01-02; the first expiry has not been seen yet.
- Email works (since 2027-01-02) and `REGISTRATION=open` is set (not yet); otherwise nobody from the store can make an account.
- The reverse proxy writes no access log, or the statement says that it keeps addresses, and for how long. Checked on 2027-01-02: Coolify's Traefik runs without one.
- PostgreSQL's own log holds no email addresses: `log_error_verbosity` is `terse` for the database ([deployment.md](deployment.md), step 11). Set on 2027-01-02.
- `PRIVACY_URL` points to the published statement, so that the `/pair` page shows it to whoever registers (the server does not open registration without it). The files themselves will do: `https://github.com/ArturSharafutdinov/PigeonDrop/blob/main/docs/store/privacy.{lang}.md`.

Screenshots are made from a complete run of the device lab on the version that is submitted:

```bash
node scripts/store-screenshots.mjs device-lab/out/<run>
```

## Before submitting

- Fill in the blanks in `docs/store/` and make the screenshots again.
- Raise `version.name` and `version.code` in `app.json`, and `version` in `package.json`.
- Build with the real `config.js` and check that `SERVER_URL` is the public server.
- Decide about the intermediate products: by default the `.zab` carries them, and Zepp may then rebuild the app for new watches by itself. `zeus prune --ip` removes them, and then every new kind of watch needs an upload.
- On a real watch, in both languages: record with the button on the screen and with the shortcut button, cancel, play, pair, send a 60 s recording, open every page, go back by swiping.
- A complete run of the [device lab](device-lab.md) passes (exit status 0) before anybody tries the build on a watch: every page and the failure cases on seven models, 466 and 480 px, with and without a shortcut key, in both languages.
