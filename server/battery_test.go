package main

import (
	"strings"
	"testing"
)

func pct(v int) *int { return &v }

func TestBatteryLevels(t *testing.T) {
	cases := []struct {
		msg  message
		want batteryLevel
	}{
		{message{}, batteryUnknown},                // USB power
		{message{BatteryMV: 3280}, batteryUnknown}, // no estimate
		{message{BatteryMV: 3280, BatteryPct: pct(63)}, batteryOK},
		{message{BatteryMV: 3210, BatteryPct: pct(25)}, batteryLow},
		{message{BatteryMV: 2950, BatteryPct: pct(5)}, batteryCritical},
		{message{BatteryMV: 2800, BatteryPct: pct(-3)}, batteryCritical}, // clamped to 0
	}
	for _, tc := range cases {
		var b battery
		b.update(tc.msg)
		if got := b.level(); got != tc.want {
			t.Errorf("%+v: level %d, want %d", tc.msg, got, tc.want)
		}
	}
}

func TestBatteryStatusTellsVoltsAndAdvice(t *testing.T) {
	b := battery{mv: 3280, pct: 63}
	if s := b.status(); !strings.Contains(s, "3,28 V") || !strings.Contains(s, "dost") {
		t.Fatalf("ok status: %q", s)
	}
	if s := (battery{mv: 3210, pct: 25}).status(); !strings.Contains(s, "dobila") {
		t.Fatalf("low status: %q", s)
	}
	if s := (battery{mv: 2950, pct: 5}).status(); !strings.Contains(s, "co nejdřív nabít") {
		t.Fatalf("critical status: %q", s)
	}
	if s := (battery{}).status(); !strings.Contains(s, "USB") {
		t.Fatalf("unknown status: %q", s)
	}
}

func TestCriticalBatteryIsAnnouncedBeforeReady(t *testing.T) {
	ag := &fakeAgent{}
	ctx, c := dialAssistantNoHello(t, &assistant{stt: fakeSTT{"Ahoj"}, agent: ag, tts: fakeTTS{}})
	send(t, ctx, c, message{Type: "hello", Device: "chatka-box", Token: "0123456789abcdef",
		BatteryMV: 2950, BatteryPct: pct(5)})
	expect(t, ctx, c, "audio_start")
	got, done := readReply(t, ctx, c)
	if len(got) == 0 || done.Action["name"] != "battery_warning" {
		t.Fatalf("warning %d B, action %v", len(got), done.Action)
	}
	expect(t, ctx, c, "ready")
	if len(ag.asked) != 1 || !strings.Contains(ag.asked[0], "2,95 V") {
		t.Fatalf("agent asked %q", ag.asked)
	}
}

func TestLowBatteryIsNotAnnounced(t *testing.T) {
	ag := &fakeAgent{}
	ctx, c := dialAssistantNoHello(t, &assistant{stt: fakeSTT{"Ahoj"}, agent: ag, tts: fakeTTS{}})
	send(t, ctx, c, message{Type: "hello", Device: "chatka-box", Token: "0123456789abcdef",
		BatteryMV: 3210, BatteryPct: pct(25)})
	expect(t, ctx, c, "ready")
	if len(ag.asked) != 0 {
		t.Fatalf("agent asked %q", ag.asked)
	}
}
