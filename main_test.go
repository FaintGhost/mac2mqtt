package main

import (
	"github.com/egoist/mygo/i18n"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mac2mqtt/internal/config"
	"mac2mqtt/internal/service"
	"mac2mqtt/locales"
)

func testApp() *app {
	a := newApp()
	a.applyConfig(config.Default())
	a.configError = "MQTT broker is not configured yet."
	a.settingsError.Set("Enter your MQTT broker host, then save.")
	return a
}

func TestViewShowsStatusAndAbout(t *testing.T) {
	a := testApp()
	tt := ui.NewTester(a.view, 540, 700)
	if tt.HasText("Mac2MQTT") == false {
		t.Fatalf("missing app title; texts: %q", tt.Texts())
	}
	if tt.HasText("Connect your Mac to Home Assistant") == false {
		t.Fatalf("missing onboarding hero; texts: %q", tt.Texts())
	}
	if err := tt.Click("About"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Topics") == false {
		t.Fatalf("about tab did not open; texts: %q", tt.Texts())
	}
}

func TestSettingsTabShowsBrokerFields(t *testing.T) {
	a := testApp()
	a.tab.Set(tabSettings)
	tt := ui.NewTester(a.view, 540, 700)
	for _, want := range []string{"MQTT broker", "Host", "Port", "TLS", "Discovery", "Base topic"} {
		if tt.HasText(want) == false {
			t.Errorf("settings is missing %q; texts: %q", want, tt.Texts())
		}
	}
}

func TestSaveSettingsPersistsWithoutStartingService(t *testing.T) {
	a := testApp()
	a.cfgPath = filepath.Join(t.TempDir(), "config.json")
	a.draft.host.Set("broker.example")
	a.draft.clientID.Set("mac2mqtt-test")
	a.draft.deviceName.Set("Test Mac")
	a.draft.baseTopic.Set("mac2mqtt/test")
	a.draft.reporting.Set(false)
	a.draft.port.Set(1883)
	a.draft.interval.Set(30)
	a.saveSettings()
	if err := a.settingsError.Peek(); err != "" {
		t.Fatalf("save failed: %s", err)
	}
	cfg, exists, err := config.Load(a.cfgPath)
	if err != nil || exists == false {
		t.Fatalf("load saved config: %v, exists=%v", err, exists)
	}
	if cfg.Broker.Host != "broker.example" || cfg.Reporting.Enabled {
		t.Errorf("saved config = %+v", cfg)
	}
}

// TestSettingsSaveAsTheyChange checks that Settings has no save button to
// press: a change saves once no field is being edited.
func TestSettingsSaveAsTheyChange(t *testing.T) {
	a := connectedTestApp()
	a.cfgPath = filepath.Join(t.TempDir(), "config.json")
	a.tab.Set(tabSettings)
	tt := ui.NewTester(a.view, 820, 660)
	tt.Frame()
	if tt.HasText("Save & Reconnect") {
		t.Errorf("settings still has a save button")
	}
	a.draft.reporting.Set(false)
	a.draft.deviceName.Set("Studio")
	tt.Frame()
	if err := a.settingsError.Peek(); err != "" {
		t.Fatalf("save failed: %s", err)
	}
	cfg, exists, err := config.Load(a.cfgPath)
	if err != nil || !exists {
		t.Fatalf("load saved config: %v, exists=%v", err, exists)
	}
	if cfg.HomeAssistant.DeviceName != "Studio" || cfg.Reporting.Enabled {
		t.Errorf("saved config = %+v", cfg)
	}
}

// TestSettingsSaveAfterEditing checks that a field being typed in does not
// save at each key, nor as the focus moves on to another field, and that
// the edit saves once no field has the focus: on a switch, or as another
// tab is chosen.
func TestSettingsSaveAfterEditing(t *testing.T) {
	field := func(tt *ui.Tester, title string) ui.Point {
		r, ok := tt.Find(title)
		if !ok {
			t.Fatalf("no %s row; texts: %q", title, tt.Texts())
		}
		return ui.Point{X: 660, Y: r.Y + r.H/2}
	}
	for _, leave := range []struct {
		name string
		by   func(tt *ui.Tester) error
	}{
		{"to a switch", func(tt *ui.Tester) error { return tt.Click("TLS") }},
		{"to another tab", func(tt *ui.Tester) error { return tt.Click("Overview") }},
	} {
		t.Run(leave.name, func(t *testing.T) {
			a := connectedTestApp()
			a.cfgPath = filepath.Join(t.TempDir(), "config.json")
			cfg := a.cfg.Peek()
			cfg.Reporting.Enabled = false
			a.applyConfig(cfg)
			a.tab.Set(tabSettings)
			tt := ui.NewTester(a.view, 820, 660)
			tt.Frame()
			tt.ClickAt(field(tt, "Host"))
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("broker.test")
			if got := a.draft.host.Peek(); got != "broker.test" {
				t.Fatalf("typed into the wrong place: host field = %q", got)
			}
			tt.ClickAt(field(tt, "Port"))
			if got := a.cfg.Peek().Broker.Host; got != "192.168.1.10" {
				t.Fatalf("saved while editing: host = %q", got)
			}
			if err := leave.by(tt); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if got := a.cfg.Peek().Broker.Host; got != "broker.test" {
				t.Errorf("host = %q after leaving the field, want broker.test", got)
			}
			if a.editing.Peek() {
				t.Errorf("still editing after leaving the field")
			}
			cleanGraph(t, tt)
		})
	}
}

func TestSaveDisabledConfigWithoutBrokerHost(t *testing.T) {
	a := testApp()
	a.cfgPath = filepath.Join(t.TempDir(), "config.json")
	a.draft.reporting.Set(false)
	a.draft.host.Set("")
	a.draft.port.Set(1883)
	a.draft.interval.Set(30)
	a.saveSettings()
	if err := a.settingsError.Peek(); err != "" {
		t.Fatalf("save failed: %s", err)
	}
	cfg, exists, err := config.Load(a.cfgPath)
	if err != nil || exists == false {
		t.Fatalf("load saved config: %v, exists=%v", err, exists)
	}
	if cfg.Reporting.Enabled || cfg.Broker.Host != "" {
		t.Errorf("saved config = %+v", cfg)
	}
}

func TestCleanupTopics(t *testing.T) {
	old := testApp().cfg.Peek()
	old.Broker.Host = "broker.example"
	old.HomeAssistant.DiscoveryPrefix = "homeassistant"
	old.HomeAssistant.BaseTopic = "mac2mqtt/old"
	old.Broker.ClientID = "mac2mqtt-old"
	old.Reporting.Retain = true
	next := old
	next.HomeAssistant.BaseTopic = "mac2mqtt/new"
	next.Broker.ClientID = "mac2mqtt-new"
	topics := cleanupTopics(old, next)
	if len(topics) < 14 {
		t.Errorf("cleanup topics = %v", topics)
	}
	want := map[string]bool{
		"mac2mqtt/old/state":        true,
		"mac2mqtt/old/availability": true,
	}
	for _, topic := range topics {
		delete(want, topic)
	}
	if len(want) != 0 {
		t.Errorf("missing cleanup topics: %v", want)
	}
	next.HomeAssistant.BaseTopic = old.HomeAssistant.BaseTopic
	next.Broker.ClientID = old.Broker.ClientID
	next.Reporting.Retain = false
	topics = cleanupTopics(old, next)
	if len(topics) != 1 || topics[0] != "mac2mqtt/old/state" {
		t.Errorf("retain cleanup = %v", topics)
	}
}

func TestStatus(t *testing.T) {
	a := testApp()
	if st := a.status(); st.label != locales.StatusNotConfigured() {
		t.Errorf("no host = %q", st.label)
	}
	a = connectedTestApp()
	if st := a.status(); st.label != locales.StatusConnected() || st.phase != service.PhaseOnline {
		t.Errorf("online = %+v", st)
	}
	a.mqttStatus.Set(service.Status{Phase: service.PhaseError, LastError: "refused"})
	if st := a.status(); st.label != locales.StatusConnectionError() || st.detail != "refused" {
		t.Errorf("error = %+v", st)
	}
	a.editConfig(func(c *config.Config) { c.Reporting.Enabled = false })
	if st := a.status(); st.label != locales.StatusPaused() || st.phase != service.PhaseIdle {
		t.Errorf("paused = %+v", st)
	}
}

func TestLocalNetworkBlocked(t *testing.T) {
	refused := "network Error : dial tcp 192.168.50.86:1883: connect: no route to host"
	for _, c := range []struct {
		err, host string
		want      bool
	}{
		{refused, "192.168.50.86", true},
		{refused, "homeassistant.local", true},
		{refused, "homeassistant", true},
		{refused, "10.0.0.2", true},
		{"dial tcp 100.101.164.49:1883: connect: no route to host", "100.101.164.49", false}, // Tailscale's, not local
		{refused, "mqtt.example.com", false},
		{"connection refused", "192.168.50.86", false},
	} {
		if got := localNetworkBlocked(c.err, c.host); got != c.want {
			t.Errorf("localNetworkBlocked(%q, %q) = %v, want %v", c.err, c.host, got, c.want)
		}
	}
	a := connectedTestApp()
	a.editConfig(func(c *config.Config) { c.Broker.Host = "192.168.50.86" })
	a.mqttStatus.Set(service.Status{Phase: service.PhaseError, LastError: refused})
	if st := a.status(); st.headline != locales.LocalNetworkBlocked() || st.action == nil {
		t.Errorf("status = %+v, want the Local Network hint with its action", st)
	}
}

// TestLanguageAppliesAtOnce checks that a language chosen in Settings
// applies and saves, without the settings' autosaving taking it first.
func TestLanguageAppliesAtOnce(t *testing.T) {
	var set []string
	defer func(was func(string)) { setLocale = was }(setLocale)
	setLocale = func(tag string) { set = append(set, tag) }

	a := connectedTestApp()
	a.cfgPath = filepath.Join(t.TempDir(), "config.json")
	a.tab.Set(tabSettings)
	tt := ui.NewTester(a.view, 820, 660)
	tt.Frame()
	a.draft.language.Set("zh-Hans")
	tt.Frame()
	if !slices.Equal(set, []string{"zh-Hans"}) {
		t.Errorf("locales set = %q, want [zh-Hans]", set)
	}
	cfg, _, err := config.Load(a.cfgPath)
	if err != nil || cfg.UI.Language != "zh-Hans" {
		t.Errorf("saved language = %q (%v), want zh-Hans", cfg.UI.Language, err)
	}
}

// TestLastCheckFollowsTime checks that how long ago the last update check
// was moves on as time does, with nothing else changing.
func TestLastCheckFollowsTime(t *testing.T) {
	defer i18n.SetLocaleFunc(func() string { return "en" })
	i18n.SetLocaleFunc(func() string { return "en" })
	a := connectedTestApp()
	a.lastUpdateCheck.Set(time.Unix(1_000_000, 0)) // the Tester's clock
	a.tab.Set(tabSettings)
	tt := ui.NewTester(a.view, 820, 660)
	tt.Frame()
	if !tt.HasText("now") {
		t.Fatalf("no last check; texts: %q", tt.Texts())
	}
	tt.Advance(5 * time.Minute)
	if !tt.HasText("5 minutes ago") {
		t.Errorf("last check did not move on; texts: %q", tt.Texts())
	}
	a.tab.Set(tabAbout)
	tt.Frame()
	if tt.Timers() > 0 {
		t.Errorf("%d timers left with the page gone", tt.Timers())
	}
}
