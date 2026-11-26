# ESP32 voice assistant

[![CI](https://github.com/petr-komin/esp32-voice-assistant/actions/workflows/ci.yml/badge.svg)](https://github.com/petr-komin/esp32-voice-assistant/actions/workflows/ci.yml)

*Česky: [README.cs.md](README.cs.md)*

A battery-powered voice terminal: an ESP32 with a MEMS microphone, a speaker and
three status LEDs streams speech over a WebSocket to a server, which transcribes
it, lets an LLM act on it (the first application is heating control for a
cottage) and answers with synthesised speech. No wake word and no display: the
device wakes on a shake and starts listening.

The project is built step by step; each step is a working, tested system.

| Step | Status |
|---|---|
| 1. Hardware bring-up, voice activity detection, local echo | **done** (ESP-IDF) |
| 2. Echo through the server over WebSocket | **done** |
| 3. TLS (`wss://`) with certificate verification, nginx | **done** (production on s10) |
| 4. Speech-to-text, LLM with tools, text-to-speech | **works** on the device over the LAN |
| 5. Deep sleep, wake on shake, battery | **in progress** (sleep and wake-up done) |
| 6. Signed OTA updates, secure boot, flash encryption | planned |

## Architecture

```
┌──────────── ESP32 ─────────────┐        ┌────────── server (Docker) ──────────┐
│ INMP441 ─I2S1─▶ dsp ─▶ vad ─┐  │  wss   │  nginx (TLS) ─▶ voice service (Go)  │
│                             ├─▶├───────▶│      STT ─▶ LLM + tools ─▶ TTS      │
│ MAX98357A ◀─I2S0─ playback ◀┘  │        │                 │                   │
│ LEDs ◀─ status_led             │        │        heating schedule, sensors    │
└────────────────────────────────┘        └─────────────────────────────────────┘
```

* **firmware/** – ESP-IDF 6.0 (C11), FreeRTOS tasks, one component per concern:
  * `dsp` – microphone sample conversion, DC blocking, levels (pure C, host-tested)
  * `vad` – energy-based voice activity detection with adaptive noise floor and
    pre-roll buffer (pure C, host-tested)
  * `audio` – I2S capture and playback on the `i2s_std` driver
  * `status_led` – device state on three LEDs, timer-driven blinking
  * `main` – application; pins and tuning in `menuconfig` (*Voice terminal* menu)
* **server/** – Go service, WebSocket protocol, static binary on `scratch`.
* **docs/protocol.md** – device ↔ server protocol.
* **SECURITY.md** – threat model and vulnerability reporting.

## Engineering practices

* Reproducible builds: firmware is built in the pinned `espressif/idf:v6.0.3`
  container, the same locally and in CI.
* Warnings as errors (`-Wall -Wextra -Wshadow -Wdouble-promotion …`), stack
  protector, FreeRTOS stack canaries, task watchdog, brown-out detection.
* Hardware-independent logic is unit-tested on the host with Unity under
  AddressSanitizer and UBSan.
* `clang-format` and `cppcheck` for the firmware; `gofmt`, `go vet`, race
  detector and `govulncheck` for the server.
* No dynamic allocation in the audio path; buffers are sized at start-up.
* CI on every push; GitHub Actions pinned to commit SHAs, Dependabot updates.

## Hardware (ESP32-WROOM-32 dev board)

| ESP32 | MAX98357A | INMP441 | LEDs (via 220–330 Ω to GND) |
|---|---|---|---|
| GPIO 27 | BCLK | | |
| GPIO 26 | LRC | | |
| GPIO 25 | DIN | | |
| GPIO 33 | | SCK | |
| GPIO 32 | | WS | |
| GPIO 35 | | SD | |
| GPIO 21 | | | green – listening (on), recording (blinking) |
| GPIO 18 | | | yellow – busy (on), playing (blinking) |
| GPIO 2 | | | red – error (on), offline (blinking) |
| GPIO 13 | SD (shutdown) | | |
| GPIO 34 | | | battery divider (see below) |
| 3V3 | VIN | VDD | |
| GND | GND | GND, L/R | cathodes |

All pins can be changed in `idf.py menuconfig` → *Voice terminal* → *Pin assignment*.

**Deep sleep and wake-up.** A vibration switch (normally open, e.g.
SW-18010P) goes between GPIO 4 and GND; the internal pull-up is used, and an
optional 100 nF capacitor across the switch stretches its short pulses and
filters bounce. After `VT_SLEEP_AFTER_S` (default 60 s) without speech, a reply
or shaking, the device closes the connection, switches Wi-Fi off, shuts the
amplifier down and enters deep sleep; shaking it boots it again. GPIO 13 drives
the amplifier's SD pin: low (shutdown) whenever nothing is playing and held
low during deep sleep. Driven high it selects the left channel, which carries
the same mono audio.

**Battery voltage.** GPIO 34 (ADC1; ADC2 is blocked by Wi-Fi) measures the
cell through a 1 MΩ + 1 MΩ divider with 100 nF from the pin to GND. The divider
draws about 2 µA, and the capacitor supplies the ADC's sampling current. The
voltage is logged, sent to the server in `hello` and checked at start-up and
every minute; below `VT_BATTERY_CUTOFF_MV` (2.9 V for LiFePO4, 3.3 V for
LiPo) the device does not start Wi-Fi: it says "my battery is empty" from a
clip built into the firmware (`firmware/main/clips/`, made with
`server/cmd/tts-clip`) and goes back to deep sleep. Above that, the server
answers questions about the battery and reminds you to charge it (see
[docs/protocol.md](docs/protocol.md#battery)). Under 1.5 V the pin reads
"no battery" (USB power) and the check is skipped. To calibrate, measure the
cell with a voltmeter and scale `VT_BATTERY_DIVIDER_X100` by measured /
reported voltage.

## Building the firmware

Requires Docker only; `scripts/idf.sh` runs `idf.py` in the ESP-IDF container
and passes serial ports through.

```sh
scripts/idf.sh set-target esp32        # once
scripts/idf.sh build
scripts/idf.sh -p /dev/ttyUSB0 flash
scripts/host-tests.sh                  # unit tests on the PC
```

Keep `scripts/monitor.py` running in a second terminal: it releases the serial
port while `scripts/idf.sh` flashes, then reconnects and resets the board so the
full boot log is shown. Output is also appended to `logs/serial.log`.

Speak near the microphone: the green LED blinks while recording, then the
recording is played back while the yellow LED blinks. Voice activity detection
is tuned in `menuconfig` → *Voice terminal* → *Voice activity detection*.

## Running the server

```sh
cd server
docker build -t voice-server .
docker run --rm -p 127.0.0.1:8090:8090 -e VOICE_TOKEN="$(openssl rand -hex 16)" voice-server
```

| Variable | Meaning |
|---|---|
| `VOICE_TOKEN` | shared device token, at least 16 characters (required) |
| `LISTEN_ADDR` | default `:8090` |
| `RECORD_DIR` | optional; every utterance is saved there as WAV for debugging |
| `LLM_API_KEY`, `LLM_MODEL`, ... | the agent (see `secrets/server.env.example`); without a key the server echoes |
| `ECHO` | `1`: echo even with a key, and log a transcript of each recording |
| `LOG_FORMAT` | `text` for a readable console log (default JSON) |

With an API key, each recording goes through speech-to-text (xAI, Czech),
the agent with its tools, and text-to-speech; the reply is streamed back as
PCM frames. Errors in each stage reach the device as `stt_failed`,
`llm_failed` or `tts_failed`. A recording that is only noise gets a short
"I did not understand" without a model call. Each device keeps its own
conversation (20 messages, forgotten after 5 minutes of silence).

For development against a real board on the LAN. The development server
speaks plain `ws://`, which the firmware refuses by default: enable
menuconfig *Voice terminal* → *Allow unencrypted ws://* and provision the
device with the `ws://` URI that `scripts/dev-server.sh` prints.

```sh
scripts/dev-server.sh           # full assistant, readable log
scripts/dev-server.sh --echo    # echo the recording back and log its transcript
```

Without hardware, `server/cmd/voice-send` plays the device's part: it sends
a WAV to the server and saves the spoken reply.

In production the container port is published on localhost only and nginx
terminates TLS in front of it (`/voice` location with WebSocket upgrade).

## Voice agent (text console)

The AI part is developed on text first: the input is what the user would say,
the output is the sentence that will go to text-to-speech. The agent
(`server/internal/agent`) calls an OpenAI-compatible chat API with function
calling (xAI by default) and may run helper scripts from `server/tools/` to
fetch data before it answers, for at most four model calls per utterance.
The answer is spoken with xAI text-to-speech as 16 kHz 16-bit mono PCM, the
format the device plays, through the PulseAudio/PipeWire socket of the host.

```sh
cp secrets/server.env.example secrets/server.env   # set LLM_API_KEY, WEATHER_LAT/LON
chmod 600 secrets/server.env
scripts/chat.sh -v                                  # interactive, spoken answers, logs tool calls
scripts/chat.sh --text                              # text only
scripts/ask.sh "Jaké bude zítra počasí?"         # one question, answer on stdout
```

A tool is a JSON manifest plus an executable in `server/tools/`
(see `get_weather_forecast.json`). Model output is untrusted, so tools run
without a shell, only from that directory, with arguments validated against
the declared parameters and passed as JSON on stdin, with a minimal
environment (only the variables the manifest lists), a timeout that kills the
whole process group, and output capped at 8 KB. Tool results are given to the
model as data, and the system prompt tells it not to follow instructions in
them.

## License

[GPL-3.0](LICENSE)
