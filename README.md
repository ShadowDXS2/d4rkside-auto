# D4RKSIDE Auto (d4rkside-auto)

The car side of [D4RKSIDE Linux](https://github.com/ShadowDXS2/D4RKSIDE-Linux):
a Linux phone as an Android Auto device. Tested with a Google Pixel 7 Pro in a
Ford F-150 with SYNC 4, over the cable and wirelessly.

One repository, two parts:

- **The daemon**, at the top: D4RKSIDE's fork of
  [cargadgetd](https://github.com/MrCyjaneK/cargadgetd) by Czarek Nakamoto
  (MrCyjaneK), the phone side of the Android Auto protocol. All credit for
  the daemon, the protocol work and the plugin system goes to him and
  cargadgetd's contributors; D4RKSIDE's changes are the commits after
  `f478a67`. GPLv3, as upstream (LICENSE).
- **The car screen**, in `apps/` and `tools/`: written for D4RKSIDE and moved
  here from D4RKSIDE-Linux with their history. MIT (LICENSE-MIT), as there.

| Path | What |
|---|---|
| `apps/shell` | D4RKSIDE's car shell, in the phone's theme, icons and wallpaper |
| `apps/mapcore` | the CoMaps map engine, drawing with no window, as a service |
| `apps/mapview` | the car's CoMaps map: search, routes, turn guidance, speed |
| `apps/sats` | Satellites: the sky over the car and every satellite's signal |
| `apps/packaging` | the d4rkside-auto service and the USB car mode |
| `tools/dhu.sh` | Google's Desktop Head Unit on a laptop, for testing at a desk |
| `tools/maps`, `tools/music.patch` | D4RKSIDE's changes to cargadgetd's Maps and Music apps |
| `tools/pipewire` | the call-audio helper |

Built and installed on the phone by D4RKSIDE-Linux's
`device/cheetah/58-auto.sh` and `58-mapcore.sh`, with this repository
checked out beside that one. The certificate a car checks is Google's and is
never in this repository: `58-auto.sh certs` pulls it from an Android Auto
APK you supply.

What D4RKSIDE adds to the daemon:

- `gps.backend: nmea`, the phone's own GNSS receiver
- a full video frame every two seconds, so a head unit whose decoder starts
  late still gets a picture
- an answer to the head unit's UI config request (a Ford with SYNC 4 shows a
  blank screen without it)
- the phone's sound to the car without a growing backlog
- `d4certs`, a command line for cargadgetd's certificate extractor

## How it's made

D4RKSIDE's part of this repository is written by Branndon (ShadowDXS2)
together with Claude, Anthropic's AI model, which co-authored much of the
code, scripts and documentation. Branndon directs the work, tests every
change in his own truck and on his own phone, and decides what goes in.
cargadgetd itself is Czarek Nakamoto's and its contributors' work.

The upstream README follows.

---

## cargadgetd (upstream README)

Let's talk to the car :D

Wip, early access whatever, can be downloaded from ftuna.eu repositories

Talks to the car over USB (maybe wireless in future idk), using android auto protocol.

## Screenshots

![1](./screenshots/screenshot1.png)

|  |  |  |  |
|:-:|:-:|:-:|:-:|
| ![2](./screenshots/screenshot2.png) | ![3](./screenshots/screenshot3.png) | ![4](./screenshots/screenshot4.png) | ![5](./screenshots/screenshot5.png) |
| ![6](./screenshots/screenshot6.png) | ![7](./screenshots/screenshot7.png) | ![8](./screenshots/screenshot8.png) | ![9](./screenshots/screenshot9.png) |
| ![10](./screenshots/screenshot10.png) | ![11](./screenshots/screenshot11.png) | ![12](./screenshots/screenshot12.png) | ![13](./screenshots/screenshot13.png) |
| ![14](./screenshots/screenshot14.png) | ![15](./screenshots/screenshot15.png) | ![16](./screenshots/screenshot16.png) | ![17](./screenshots/screenshot17.png) |


Cargadgetd is fully modular and customizable. You can create your own shells, apps, plugins.. Everything!

Apps:

- [Settings](https://github.com/MrCyjaneK/cargadgetd_app_settings)
- [Maps](https://github.com/MrCyjaneK/cargadgetd_app_maps)
- [Music](https://github.com/MrCyjaneK/cargadgetd_app_music)
- [Link](https://github.com/MrCyjaneK/cargadgetd_app_link)
- [Sats](https://github.com/MrCyjaneK/cargadgetd_app_sats)
- [Shells](https://github.com/MrCyjaneK/cargadgetd_app_shells)
- [Hello World!](https://github.com/MrCyjaneK/cargadgetd_app_hello)
- [Fyne Sample](https://github.com/MrCyjaneK/cargadgetd_app_sample)

Shells:
- [Neon](https://github.com/MrCyjaneK/cargadgetd_shell_neon)
- [Basic](https://github.com/MrCyjaneK/cargadgetd_shell_basic)

If you have any questions feel free to open an issue or contact me on Telegram - at the [Sailfish fan club](https://t.me/SFOSFanclub).

----

Special thanks to Grigorii Goncharov for the awesome project logo!