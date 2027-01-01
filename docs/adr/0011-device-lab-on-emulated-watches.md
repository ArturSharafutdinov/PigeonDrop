# 0011. Every watch model is tested on an emulator, by scripts

Status: **accepted**, 2027-01-01.

## Context

The app is meant for every round Zepp OS 4.0 watch and for watches of other makers later. There is one real watch to try it on, and its owner's time is the scarcest thing in the project. The unit tests run on stubs: they cannot show a text cut off by a round display or a package that does not open.

## Decision

A lab in this repository (`device-lab/`) runs the real package on Zepp's own system images in QEMU, with the real Side Service and a stand-in server, and writes one machine-readable report. A person tries a build on a watch only after a complete run has passed. The core and the report know nothing about Zepp OS, so that another platform is a new folder and not a new lab. See [`docs/device-lab.md`](../device-lab.md).

## Why not

- **The Zepp OS Simulator itself.** A window to click in, one watch at a time, a Zepp login. Its emulator and images do the work without it.
- **Driving the simulator's window.** Slow, breaks with every redesign, and takes over the computer.
- **Only more unit tests.** They test what the code says, not what the watch shows.
- **A farm of real watches.** The only way to cover the microphone and Bluetooth, and out of proportion here.

## What it costs

- It relies on protocols Zepp does not document. Versions are pinned by checksum; an update of the simulator is a piece of work.
- It covers 7 of the 12 models the app is for: Zepp has no image for the others (*source*).
- Windows only so far, so it runs on a developer's computer and not in CI. The simulator exists for Linux; its emulator has not been tried.
- The recorder in the emulator is the lab's. Everything about real sound stays with the real watch.
