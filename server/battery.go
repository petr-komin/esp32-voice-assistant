package main

import (
	"fmt"
	"strings"
)

// Battery thresholds on the charge the device estimates from its voltage
// (the device knows its cell chemistry, the server does not).
const (
	batteryLowPct      = 30 // mention charging as a side note
	batteryCriticalPct = 10 // warn right after connecting; the device will cut off soon
)

type batteryLevel int

const (
	batteryUnknown batteryLevel = iota // USB power or an old firmware
	batteryOK
	batteryLow
	batteryCritical
)

// battery is the last state a device reported in hello or start.
type battery struct {
	mv  int // 0: not reported
	pct int
}

// update takes the battery fields of a message, if it has them.
func (b *battery) update(msg message) {
	if msg.BatteryMV > 0 && msg.BatteryPct != nil {
		b.mv, b.pct = msg.BatteryMV, min(max(*msg.BatteryPct, 0), 100)
	}
}

func (b battery) level() batteryLevel {
	switch {
	case b.mv <= 0:
		return batteryUnknown
	case b.pct < batteryCriticalPct:
		return batteryCritical
	case b.pct < batteryLowPct:
		return batteryLow
	default:
		return batteryOK
	}
}

// volts formats the voltage the Czech way, e.g. "3,28 V".
func (b battery) volts() string {
	return strings.Replace(fmt.Sprintf("%.2f V", float64(b.mv)/1000), ".", ",", 1)
}

// status tells the model about the battery, for the system prompt.
func (b battery) status() string {
	head := fmt.Sprintf("Baterie krabičky: %s, odhadem %d %% nabití", b.volts(), b.pct)
	switch b.level() {
	case batteryOK:
		return head + ", to je dost. Baterii zmiň, jen když se na ni někdo zeptá."
	case batteryLow:
		return head + ", to už je málo. Na konci odpovědi krátce poznamenej, že by ses ráda " +
			"dobila; v jednom rozhovoru to neopakuj pořád dokola."
	case batteryCritical:
		return head + ", baterie je skoro vybitá a krabička se brzy sama vypne. Ke každé " +
			"odpovědi naléhavě připoj, že potřebuješ co nejdřív nabít."
	default:
		return "Krabička teď běží z USB, napětí baterie se neměří."
	}
}

// batteryWarningPrompt asks for the spoken warning after connecting with a
// nearly empty battery.
func batteryWarningPrompt(b battery) string {
	return fmt.Sprintf("[Systémová zpráva, ne od uživatele: krabička se právě připojila a má "+
		"skoro vybitou baterii (%s, asi %d %%). Jednou nebo dvěma krátkými větami naléhavě "+
		"požádej, ať tě někdo co nejdřív nabije. Nepoužívej nástroje.]", b.volts(), b.pct)
}
