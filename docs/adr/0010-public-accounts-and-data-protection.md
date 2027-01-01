# 0010. Accounts for everybody, and how their recordings are protected

Status: **accepted** in the main points, 2027-01-01, and being built; what is done is in the table. Decided since the proposal was written:

- The order is deleting an account, then emails with registration still by invitation, then encryption on the server, and only then open registration.
- Nothing is encrypted by the app between the watch and the phone: what Bluetooth itself gives is considered enough. From the phone on it is HTTPS.
- Section 4 (a server of your own that does everything) is not decided.

| Step | State |
|---|---|
| Deleting an account; backups for 30 days | built; the retention is changed by the operator in Backrest |
| Email: confirmation, password reset; `REGISTRATION=open` | built and switched off: the operator sets up a mail service ([deployment.md](../deployment.md), step 11), and registration opens last. Instead of unconfirmed accounts that expire after 24 hours, an account is not created until its address is confirmed |
| Encryption of recordings and transcripts | built and off until the operator sets `ENCRYPTION_KEY` ([deployment.md](../deployment.md), step 12). Not behind `storage.Store` as proposed: a file's name does not tell whose it is, so the code that reads or writes a recording passes the account |
| Fair queue and the limits | built: accounts take turns in the recognition queue, 60 minutes of recognition per account and day (`STT_DAILY_MINUTES`), 100 accounts (`MAX_ACCOUNTS`), 5 registrations per client address and day. There is no separate ceiling on the total storage: accounts × 100 MiB is one |
| Opening registration | to do: the operator switches on encryption and email, then `REGISTRATION=open` |

The rest is the proposal as it was written. Every number that is not marked otherwise is an estimate.

## Context

The watch app is going to a public store, and apps for watches of other makers are meant to follow with the same functions. People who find it there have to be able to use it: it is a voice recorder that works alone, and anybody may open an account on the PigeonDrop server. Today accounts are by invitation, for people the operator knows, and much is built on that:

- Recordings are plain files and transcripts are plain text in PostgreSQL. Both go into the backups, where a transcript stays **up to a year** after it was deleted.
- An account cannot be deleted. There is no email confirmation and no password reset (the operator does it by hand).
- One recording is recognized at a time. A minute of audio takes 12 to 21 s on the VPS (*measured*, ADR 0006), so the service manages about 170 to 300 full-length recordings an hour. One watch may send 60 an hour: **three to five busy watches fill it**, and everybody else waits.
- Storage is limited per account (100 MiB) but not in total: a hundred full accounts are about 10 GB.

## What each way of use gives

The same on every watch, whoever makes it:

| | Recorder only | PigeonDrop account | Server of your own |
|---|---|---|---|
| Record, play, cancel | yes | yes | yes |
| Sent automatically, queue on the watch | no | yes | yes |
| Transcripts, web page, Telegram | no | yes | only if the server is a PigeonDrop server (see below) |
| Who can read the recordings | nobody else | the operator, technically | you |

## Proposal

### 1. Encryption on the server, not end to end

| | End to end | On the server (proposed) |
|---|---|---|
| The server can recognize speech and send to Telegram | **no** | yes |
| A stolen disk, database dump or backup is useless | yes | yes, without the key |
| The operator, or someone who controls the running server, cannot read | yes | **no** |

Transcripts and Telegram need the audio in the clear, so end-to-end encryption would remove what the account is for. A person who does not want to trust the operator has a server of their own.

- Every account gets a random 256-bit key. It encrypts the account's recordings (files) and transcripts (column) with AES-256-GCM; the ids of the account and the recording are authenticated with the data, so one cannot be swapped for another.
- The accounts' keys are stored encrypted with a master key, which comes from the server's environment. It is never in the database, in a log, or in the same backup as the data. Replacing it re-encrypts the small keys and not the recordings.
- A recording is at most 512 KiB, so it is encrypted and decrypted whole, in memory, behind the existing `storage.Store` interface. Playback, the archive, recognition and Telegram do not change.
- Existing recordings are encrypted by a background pass. Both forms are readable until it ends.
- **Losing the master key loses every recording.** It needs its own copy, kept apart from the backups, before this is switched on. The restore check in `tools/backup` has to learn to open a recording.

Stays readable in the database: email (needed to sign in), times, sizes, the Telegram chat id and name.

### 2. Deleting means deleted

- *Delete account* on the page, confirmed with the password: recordings, transcripts, devices, sessions, the Telegram link and the key. Messages already in the Telegram chat stay there, and the page says so.
- Backups are kept for **30 days** instead of a year, so what was deleted is really gone within a month, and the privacy statement can promise that.

### 3. Open registration

- `REGISTRATION=invite|open`, `invite` by default, so servers other people run do not change.
- The email is confirmed by a code before the account can store anything; unconfirmed accounts go after 24 hours. Password reset by email; changing the email; a list of sessions that can be ended.
- This needs a mail service (SMTP settings). It is a third party that sees the addresses.
- Limits: registrations per address, a ceiling on the number of accounts and on the total storage, and minutes of recognition per account per day. The recognition queue takes accounts in turn instead of strictly by age, so that one busy watch cannot hold up everybody.

### 4. A server of your own that does everything

Today such a server only receives audio, unless a person builds the watch app themselves: pairing always goes to the address compiled into the app. Proposed:

- The page of a PigeonDrop server makes a device token by hand (*Add a watch by token*). The address and the token are entered in the existing form, and a person's own PigeonDrop server then gives them transcripts and Telegram too, with the app from the store.
- The watch checks the address and the token **before** it saves them, so a typing mistake is seen at once and not at the first recording.
- A conformance check for people who write their own server (`docs/personal-server.md` says it is missing).

### 5. Other watches

The HTTP contract (`docs/api.md`) and pairing do not depend on Zepp OS: a watch with its own network connection can call them directly. One thing is open: the server takes Opus only, and what the recorders of other platforms produce has not been looked at.

## Order of work

Each step is its own pull request and can be released alone:

1. Encryption of recordings and transcripts; backups for 30 days.
2. Deleting an account; the list of sessions.
3. Fair recognition queue and the new limits.
4. Email: confirmation and password reset; then `REGISTRATION=open`.
5. Tokens made by hand, the check before saving, the conformance check.
6. The privacy statement and the terms on the server's page; the store's texts and screenshots; submission.

Registration opens only after 1 to 3: nobody else's recordings should be stored before they are encrypted and can be deleted.

## Consequences

- The operator becomes responsible for other people's voice recordings, with the duties that brings where they live and where the users live. What the law asks for has **not** been checked and needs someone qualified.
- The mail service, the backup storage and Telegram have to be named in the privacy statement.
- Encryption does not protect against a break-in on the running server. The privacy statement must not promise that it does.
