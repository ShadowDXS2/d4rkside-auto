# d4rkside-cargadgetd

D4RKSIDE Linux's fork of [cargadgetd](https://github.com/MrCyjaneK/cargadgetd)
by Czarek Nakamoto (MrCyjaneK): the phone side of Android Auto, so a car's
screen runs from a Linux phone. All credit for the daemon, the protocol work
and the plugin system goes to him and cargadgetd's contributors; this fork
carries D4RKSIDE's changes (see NOTICE and the history after
`f478a67`). GPLv3, as upstream.

What the fork adds so far:

- `gps.backend: nmea`, the phone's own GNSS receiver
- a full video frame every two seconds, so a head unit whose decoder starts
  late still gets a picture
- an answer to the head unit's UI config request (a Ford with SYNC 4 shows a
  blank screen without it)
- the phone's sound to the car without a growing backlog
- `d4certs`, a command line for cargadgetd's certificate extractor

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