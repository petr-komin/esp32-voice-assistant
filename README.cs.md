# Hlasový asistent s ESP32

*English: [README.md](README.md)*

Přenosný hlasový terminál: ESP32 s MEMS mikrofonem, reproduktorem a třemi
kontrolními LED posílá řeč přes WebSocket na server. Ten ji přepíše, nechá
jazykový model provést, co je potřeba (první aplikací je ovládání topení
v chatce), a odpoví hlasem. Bez wake wordu a bez displeje, krabička se probudí
zatřesením a začne poslouchat.

Projekt vzniká po krocích jako seriál na YouTube. Každý krok je funkční
a otestovaný celek.

| Krok | Stav |
|---|---|
| 1. Oživení hardwaru, detekce řeči, místní echo | **hotovo** (ESP-IDF) |
| 2. Echo přes server po WebSocketu | **hotovo** |
| 3. TLS (`wss://`) s ověřením certifikátu, nginx | **hotovo** (produkce na s10) |
| 4. Přepis řeči, LLM s nástroji, syntéza řeči | **funguje** na krabičce po místní síti |
| 5. Deep sleep, probuzení zatřesením, baterie | **rozpracováno** (spánek a probuzení hotové) |
| 6. Podepsané OTA aktualizace, secure boot, šifrování flash | plán |

Architektura, inženýrské postupy a podrobnosti jsou v anglickém
[README.md](README.md). Protokol popisuje [docs/protocol.md](docs/protocol.md),
model hrozeb [SECURITY.md](SECURITY.md).

## Zapojení (vývojová deska ESP32-WROOM-32)

| ESP32 | MAX98357A | INMP441 | LED (přes 220–330 Ω na GND) |
|---|---|---|---|
| GPIO 27 | BCLK | | |
| GPIO 26 | LRC | | |
| GPIO 25 | DIN | | |
| GPIO 33 | | SCK | |
| GPIO 32 | | WS | |
| GPIO 35 | | SD | |
| GPIO 21 | | | zelená: poslouchám (svítí), nahrávám (bliká) |
| GPIO 18 | | | žlutá: zpracovávám (svítí), přehrávám (bliká) |
| GPIO 2 | | | červená: chyba (svítí), bez spojení (bliká) |
| GPIO 13 | SD (vypnutí) | | |
| GPIO 34 | | | dělič napětí baterie (viz níže) |
| 3V3 | VIN | VDD | |
| GND | GND | GND, L/R | katody |

Piny jdou změnit v `idf.py menuconfig` → *Voice terminal* → *Pin assignment*.

**Spánek a probuzení.** Otřesový spínač (rozpínací v klidu, např. SW-18010P)
se zapojí mezi GPIO 4 a GND, pull-up je vnitřní. Volitelný kondenzátor 100 nF
paralelně ke spínači prodlouží jeho krátké pulzy a odfiltruje zákmity. Po
`VT_SLEEP_AFTER_S` (výchozí 60 s) bez řeči, odpovědi nebo zatřesení krabička
zavře spojení, vypne Wi-Fi a zesilovač a přejde do deep sleep. Zatřesení ji
znovu spustí. GPIO 13 ovládá pin SD zesilovače: když nic nehraje, je v nule
(vypnuto) a ve spánku se v nule drží. V jedničce zesilovač hraje levý kanál,
ve kterém je stejný mono zvuk.

**Napětí baterie.** GPIO 34 (ADC1, ADC2 blokuje Wi-Fi) měří článek přes dělič
1 MΩ + 1 MΩ s kondenzátorem 100 nF z pinu na GND. Dělič bere asi 2 µA
a kondenzátor dodá proud pro vzorkování ADC. Napětí se loguje, posílá serveru
v `hello` a kontroluje se po startu a každou minutu. Pod `VT_BATTERY_CUTOFF_MV`
(2,9 V pro LiFePO4, 3,3 V pro LiPo) krabička vůbec nezapne Wi-Fi: řekne
„mám úplně vybitou baterii“ z nahrávky uložené ve firmwaru
(`firmware/main/clips/`, vytvořená nástrojem `server/cmd/tts-clip`) a znovu
usne. Nad touto hranicí server na dotaz řekne napětí a připomíná dobití
(viz [docs/protocol.md](docs/protocol.md#battery)). Pod 1,5 V
pin hlásí „bez baterie“ (napájení z USB) a kontrola se přeskočí. Kalibrace:
změř článek voltmetrem a vynásob `VT_BATTERY_DIVIDER_X100` poměrem naměřené /
hlášené napětí.

## Překlad a nahrání firmwaru

Stačí Docker. `scripts/idf.sh` spouští `idf.py` v kontejneru ESP-IDF
a předává do něj sériové porty.

```sh
scripts/idf.sh set-target esp32        # jednou
scripts/idf.sh build
scripts/idf.sh -p /dev/ttyUSB0 flash
scripts/host-tests.sh                  # unit testy na PC
```

Ve druhém okně terminálu nech běžet `scripts/monitor.py`. Při nahrávání uvolní
sériový port, po nahrání se znovu připojí a resetuje desku, takže uvidíš celý
výpis od startu. Výstup se zároveň ukládá do `logs/serial.log`.

Promluv u mikrofonu. Při nahrávání bliká zelená, pak se nahrávka přehraje
a bliká žlutá. Citlivost detekce řeči se ladí v `menuconfig` → *Voice terminal*
→ *Voice activity detection*.

## Server

```sh
cd server
docker build -t voice-server .
docker run --rm -p 127.0.0.1:8090:8090 -e VOICE_TOKEN="$(openssl rand -hex 16)" voice-server
```

`VOICE_TOKEN` je povinný (aspoň 16 znaků). `RECORD_DIR` je nepovinný: každá
nahrávka se do něj uloží jako WAV.

S API klíčem (`secrets/server.env`) jde každá nahrávka přes přepis řeči
(xAI, čeština), agenta s nástroji a syntézu řeči a odpověď se posílá zpět
v rámcích PCM. Chyba v kterékoli fázi dojde do krabičky jako `stt_failed`,
`llm_failed` nebo `tts_failed`. Na nahrávku, ve které je jen šum, odpoví
krátce „nerozuměla jsem“ bez volání modelu. Každá krabička má vlastní
konverzaci (20 zpráv, po 5 minutách ticha se zapomene). Bez klíče server
nahrávku jen vrací (echo).

Pro vývoj se skutečnou deskou v místní síti. Vývojový server používá
nešifrované `ws://`, které firmware ve výchozím nastavení odmítá: zapni
v menuconfig *Voice terminal* → *Allow unencrypted ws://* a krabičku zřiď
s `SERVER_URI=ws://…` z `scripts/dev-server.sh`.

```sh
scripts/dev-server.sh           # celý asistent, čitelný log
scripts/dev-server.sh --echo    # echo a do logu přepis každé nahrávky
```

Bez hardwaru zahraje roli krabičky `server/cmd/voice-send`: pošle WAV na
server a uloží namluvenou odpověď.

## Hlasový agent (textová konzole)

AI část se ladí nejdřív na textu: vstupem je to, co by člověk řekl, výstupem
věta, která půjde do syntézy řeči. Agent (`server/internal/agent`) volá
OpenAI-kompatibilní API s function callingem (výchozí xAI) a před odpovědí si
může skripty ze `server/tools/` zjistit data, nejvýš na čtyři volání modelu.
Odpověď se namluví přes xAI TTS jako PCM 16 kHz / 16 bit / mono, tedy ve
formátu, který přehrává krabička, a pustí se přes PulseAudio/PipeWire počítače.

```sh
cp secrets/server.env.example secrets/server.env   # LLM_API_KEY, WEATHER_LAT/LON
chmod 600 secrets/server.env
scripts/chat.sh -v                                  # interaktivně, odpovědi nahlas, vypisuje volání nástrojů
scripts/chat.sh --text                              # jen text
scripts/ask.sh "Jaké bude zítra počasí?"         # jedna otázka, odpověď na stdout
```

Nástroj je JSON manifest a spustitelný soubor v `server/tools/` (viz
`get_weather_forecast.json`). Výstup modelu je nedůvěryhodný, takže nástroje
běží bez shellu, jen z tohoto adresáře, s argumenty ověřenými podle deklarace
a předanými jako JSON na stdin, s minimálním prostředím, časovým limitem, který
zabije celou skupinu procesů, a výstupem omezeným na 8 KB.

## Licence

[GPL-3.0](LICENSE)
