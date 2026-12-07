package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mac2mqtt/internal/broker"
	"mac2mqtt/internal/config"
	"mac2mqtt/internal/system"
)

type publishedMessage struct {
	topic  string
	body   []byte
	retain bool
}

type fakeClient struct {
	mu          sync.Mutex
	published   []publishedMessage
	subscribed  map[string]func(broker.Message)
	lost        chan struct{}
	lostOnce    sync.Once
	disconnects int
	// failPublish, if set, fails publishes to the topics it reports.
	failPublish func(topic string) error
	// failConnect, if set, fails Connect.
	failConnect error
}

func newFakeClient() *fakeClient {
	return &fakeClient{
		subscribed: make(map[string]func(broker.Message)),
		lost:       make(chan struct{}),
	}
}

func (c *fakeClient) Connect(ctx context.Context) error {
	if c.failConnect != nil {
		return c.failConnect
	}
	return ctx.Err()
}
func (c *fakeClient) Publish(ctx context.Context, topic string, payload []byte, retain bool, qos byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failPublish != nil {
		if err := c.failPublish(topic); err != nil {
			return err
		}
	}
	c.published = append(c.published, publishedMessage{topic: topic, body: append([]byte(nil), payload...), retain: retain})
	return nil
}
func (c *fakeClient) PublishAll(ctx context.Context, messages []broker.Publication) error {
	for _, m := range messages {
		if err := c.Publish(ctx, m.Topic, m.Payload, m.Retain, m.QoS); err != nil {
			return err
		}
	}
	return nil
}
func (c *fakeClient) SubscribeAll(ctx context.Context, filters []string, qos byte, handler func(broker.Message)) error {
	for _, filter := range filters {
		if err := c.Subscribe(ctx, filter, qos, handler); err != nil {
			return err
		}
	}
	return nil
}
func (c *fakeClient) Subscribe(ctx context.Context, filter string, qos byte, handler func(broker.Message)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subscribed[filter] = handler
	return nil
}
func (c *fakeClient) Disconnect(ctx context.Context) error {
	c.mu.Lock()
	c.disconnects++
	c.mu.Unlock()
	return nil
}
func (c *fakeClient) Lost() <-chan struct{} { return c.lost }
func (c *fakeClient) markLost() {
	c.lostOnce.Do(func() { close(c.lost) })
}
func (c *fakeClient) disconnectCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.disconnects
}

func (c *fakeClient) messages() []publishedMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]publishedMessage(nil), c.published...)
}
func (c *fakeClient) handler(topic string) func(broker.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.subscribed[topic]
}

func testConfig() config.Config {
	c := config.Default()
	c.Broker.Host = "broker.test"
	c.Broker.ClientID = "mac2mqtt-test"
	c.HomeAssistant.BaseTopic = "mac2mqtt/test"
	c.HomeAssistant.DiscoveryPrefix = "homeassistant"
	c.HomeAssistant.DeviceName = "Test Mac"
	c.Reporting.Enabled = true
	c.Reporting.IntervalSeconds = 5
	c.Reporting.Retain = true
	c.Normalize()
	return c
}

func testSnapshot() system.Snapshot {
	level := 87.0
	charging := false
	return system.Snapshot{
		LastSeen: time.Date(2026, 10, 25, 16, 20, 0, 0, time.UTC),
		App:      system.AppInfo{Version: "0.1.0", UptimeSeconds: 42},
		Device:   system.DeviceInfo{Hostname: "test-mac", OSVersion: "15.1", Arch: "arm64", Model: "Mac mini", ModelID: "Mac16,10"},
		Network:  system.NetworkInfo{Online: true},
		Power:    system.PowerInfo{OnBattery: false, Source: "AC", BatteryPercent: &level, Charging: &charging},
		Session:  system.SessionInfo{IdleSeconds: 12},
		Audio:    &system.AudioState{Volume: 35},
	}
}

func TestManagerPublishesDiscoveryStateAndAvailability(t *testing.T) {
	fake := newFakeClient()
	m := New(Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient: func(broker.Config) broker.Client {
			return fake
		},
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	waitFor(t, func() bool { return published(fake, "mac2mqtt/test/state") })
	msgs := fake.messages()
	// What is not published, and legacy discovery, are cleared with empty
	// retained bodies.
	cleared := map[string]bool{}
	for _, msg := range msgs {
		if len(msg.body) == 0 {
			cleared[msg.topic] = msg.retain
		}
	}
	for _, topic := range []string{
		"homeassistant/media_player/mac2mqtt-test/now_playing/config",
		"homeassistant/select/mac2mqtt-test/run_shortcut/config",
	} {
		if !cleared[topic] {
			t.Errorf("%s was not cleared", topic)
		}
	}
	var state *publishedMessage
	discovery := 0
	online := false
	for i := range msgs {
		if msgs[i].topic == "mac2mqtt/test/state" {
			state = &msgs[i]
		}
		if msgs[i].topic == "mac2mqtt/test/availability" && string(msgs[i].body) == "online" && msgs[i].retain {
			if discovery > 0 {
				t.Error("availability was published after discovery")
			}
			online = true
		}
		if strings.HasPrefix(msgs[i].topic, "homeassistant/") && len(msgs[i].body) > 0 {
			discovery++
		}
	}
	if online == false {
		t.Error("availability was not published")
	}
	if state == nil {
		t.Fatal("state document was not published")
	}
	for _, msg := range msgs {
		if msg.topic != "homeassistant/sensor/mac2mqtt-test/power_source/config" {
			continue
		}
		var cfg struct {
			Device map[string]any `json:"device"`
		}
		if err := json.Unmarshal(msg.body, &cfg); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"manufacturer": "Apple", "model": "Mac mini", "model_id": "Mac16,10", "sw_version": "macOS 15.1"}
		for k, v := range want {
			if cfg.Device[k] != v {
				t.Errorf("device %s = %v, want %v", k, cfg.Device[k], v)
			}
		}
	}
	if discovery != 28 {
		t.Errorf("discovery entities = %d, want 28", discovery)
	}
	var got system.Snapshot
	if err := json.Unmarshal(state.body, &got); err != nil {
		t.Fatalf("state JSON: %v", err)
	}
	if got.Device.Hostname != "test-mac" || got.Audio == nil || got.Audio.Volume != 35 {
		t.Errorf("unexpected state: %+v", got)
	}
	if m.Status().Phase != PhaseOnline || m.Status().Published == 0 {
		t.Errorf("status = %+v", m.Status())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("manager did not stop")
	}
	msgs = fake.messages()
	last := msgs[len(msgs)-1]
	if last.topic != "mac2mqtt/test/availability" || string(last.body) != "offline" {
		t.Errorf("last publish = %+v", last)
	}
	if fake.disconnectCount() == 0 {
		t.Error("client was not disconnected")
	}
}

func TestManagerHandlesVolumeMuteAndRefreshCommands(t *testing.T) {
	fake := newFakeClient()
	volumes := make(chan int, 1)
	muted := make(chan bool, 1)
	m := New(Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient: func(broker.Config) broker.Client {
			return fake
		},
		SetVolume:  func(_ context.Context, v int) error { volumes <- v; return nil },
		SetMuted:   func(_ context.Context, v bool) error { muted <- v; return nil },
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	waitFor(t, func() bool { return fake.handler("mac2mqtt/test/volume/set") != nil && len(fake.messages()) > 0 })
	volumeHandler := fake.handler("mac2mqtt/test/volume/set")
	if volumeHandler == nil {
		t.Fatal("volume subscription missing")
	}
	volumeHandler(broker.Message{Topic: "mac2mqtt/test/volume/set", Payload: []byte("42")})
	select {
	case v := <-volumes:
		if v != 42 {
			t.Errorf("volume = %d", v)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("volume setter not called")
	}
	muteHandler := fake.handler("mac2mqtt/test/mute/set")
	if muteHandler == nil {
		t.Fatal("mute subscription missing")
	}
	muteHandler(broker.Message{Topic: "mac2mqtt/test/mute/set", Payload: []byte("ON")})
	select {
	case v := <-muted:
		if v == false {
			t.Error("mute setter got false")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("mute setter not called")
	}
	refreshHandler := fake.handler("mac2mqtt/test/refresh")
	if refreshHandler == nil {
		t.Fatal("refresh subscription missing")
	}
	before := len(fake.messages())
	refreshHandler(broker.Message{Topic: "mac2mqtt/test/refresh", Payload: []byte("PRESS")})
	waitFor(t, func() bool { return len(fake.messages()) > before })
	cancel()
	<-done
}

func TestManagerPublishesOfflineWhenConnectionIsLost(t *testing.T) {
	fake := newFakeClient()
	m := New(Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient: func(broker.Config) broker.Client {
			return fake
		},
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	waitFor(t, func() bool { return len(fake.messages()) > 0 })
	fake.markLost()
	waitFor(t, func() bool {
		for _, msg := range fake.messages() {
			if msg.topic == "mac2mqtt/test/availability" && string(msg.body) == "offline" {
				return true
			}
		}
		return false
	})
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("manager did not stop after connection loss")
	}
}

func TestManagerPublishesMediaStateAndAttributes(t *testing.T) {
	fake := newFakeClient()
	media := &system.MediaInfo{
		State:           "playing",
		Title:           "Test Song",
		Artist:          "Test Artist",
		Album:           "Test Album",
		DurationSeconds: 180,
		PositionSeconds: 12,
		PlaybackRate:    1,
	}
	snapshot := testSnapshot()
	snapshot.Media = media
	m := New(Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return snapshot },
		Media:    func(context.Context) *system.MediaInfo { return media },
		NewClient: func(broker.Config) broker.Client {
			return fake
		},
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	waitFor(t, func() bool {
		var state, attrs bool
		for _, msg := range fake.messages() {
			if msg.topic == "mac2mqtt/test/media/state" && string(msg.body) == "playing" {
				state = true
			}
			if msg.topic == "mac2mqtt/test/media/attributes" {
				var data map[string]any
				if json.Unmarshal(msg.body, &data) == nil && data["media_title"] == "Test Song" && data["media_artist"] == "Test Artist" {
					attrs = true
				}
			}
		}
		return state && attrs
	})
	cancel()
	<-done
}

func TestManagerOmitsBatteryEntitiesOnDesktop(t *testing.T) {
	fake := newFakeClient()
	desktop := testSnapshot()
	desktop.Power.BatteryPercent = nil
	desktop.Power.Charging = nil
	desktop.Power.Source = "AC"
	m := New(Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return desktop },
		NewClient: func(broker.Config) broker.Client {
			return fake
		},
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	waitFor(t, func() bool {
		for _, msg := range fake.messages() {
			if msg.topic == "mac2mqtt/test/state" {
				return true
			}
		}
		return false
	})
	for _, msg := range fake.messages() {
		if strings.Contains(msg.topic, "/battery/") || strings.Contains(msg.topic, "/charging/") {
			if len(msg.body) != 0 {
				t.Errorf("desktop published battery discovery %s: %s", msg.topic, msg.body)
			}
		}
	}
	cancel()
	<-done
}

func TestManagerClearsRetainedTopicsOfAnEarlierConfiguration(t *testing.T) {
	fake := newFakeClient()
	m := New(Options{
		Config:        testConfig(),
		Version:       "0.1.0",
		Snapshot:      func(context.Context) system.Snapshot { return testSnapshot() },
		CleanupTopics: []string{"old/discovery/config", "old/state"},
		NewClient: func(broker.Config) broker.Client {
			return fake
		},
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	waitFor(t, func() bool {
		cleared := 0
		for _, msg := range fake.messages() {
			if (msg.topic == "old/discovery/config" || msg.topic == "old/state") && msg.retain && len(msg.body) == 0 {
				cleared++
			}
		}
		return cleared == 2
	})
}

// connections hands out a new fake client for each connection.
type connections struct {
	mu      sync.Mutex
	clients []*fakeClient
	prepare func(n int, c *fakeClient)
}

func (cs *connections) dial(broker.Config) broker.Client {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c := newFakeClient()
	if cs.prepare != nil {
		cs.prepare(len(cs.clients), c)
	}
	cs.clients = append(cs.clients, c)
	return c
}

func (cs *connections) get(i int) *fakeClient {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if i >= len(cs.clients) {
		return nil
	}
	return cs.clients[i]
}

func (cs *connections) count() int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return len(cs.clients)
}

func published(c *fakeClient, topic string) bool {
	if c == nil {
		return false
	}
	for _, msg := range c.messages() {
		if msg.topic == topic {
			return true
		}
	}
	return false
}

// lastMessage is the last message published on topic, and whether one was.
func lastMessage(c *fakeClient, topic string) (publishedMessage, bool) {
	var last publishedMessage
	found := false
	for _, msg := range c.messages() {
		if msg.topic == topic {
			last, found = msg, true
		}
	}
	return last, found
}

// lastBody is the body of the last message published on topic: an empty body
// clears a retained one.
func lastBody(c *fakeClient, topic string) ([]byte, bool) {
	msg, ok := lastMessage(c, topic)
	return msg.body, ok
}

func discoveryCount(c *fakeClient) int {
	n := 0
	for _, msg := range c.messages() {
		if strings.HasPrefix(msg.topic, "homeassistant/") {
			n++
		}
	}
	return n
}

func runManager(t *testing.T, opts Options) *Manager {
	t.Helper()
	m := New(opts)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return m
}

func TestReconnectDoesNotPublishDiscoveryAgain(t *testing.T) {
	cs := &connections{}
	runManager(t, Options{
		Config:     testConfig(),
		Version:    "0.1.0",
		Snapshot:   func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient:  cs.dial,
		RetryDelay: time.Millisecond,
	})
	waitFor(t, func() bool { return published(cs.get(0), "mac2mqtt/test/state") })
	if discoveryCount(cs.get(0)) == 0 {
		t.Fatal("the first connection published no discovery")
	}
	cs.get(0).markLost()
	waitFor(t, func() bool { return published(cs.get(1), "mac2mqtt/test/state") })
	if !published(cs.get(1), "mac2mqtt/test/availability") {
		t.Error("the reconnect did not publish availability")
	}
	// The broker retains discovery: a reconnect over a slow link sends only
	// what changes.
	if n := discoveryCount(cs.get(1)); n != 0 {
		t.Errorf("the reconnect published %d discovery documents again", n)
	}
}

func TestHomeAssistantStartingRepublishesDiscovery(t *testing.T) {
	fake := newFakeClient()
	m := runManager(t, Options{
		Config:     testConfig(),
		Version:    "0.1.0",
		Snapshot:   func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient:  func(broker.Config) broker.Client { return fake },
		RetryDelay: time.Millisecond,
	})
	waitFor(t, func() bool {
		return published(fake, "mac2mqtt/test/state") && fake.handler("homeassistant/status") != nil
	})
	first := discoveryCount(fake)
	// Not within moments of publishing it: a restart sends several births.
	fake.handler("homeassistant/status")(broker.Message{Topic: "homeassistant/status", Payload: []byte("online")})
	m.PublishNow()
	waitFor(t, func() bool {
		n := 0
		for _, msg := range fake.messages() {
			if msg.topic == "mac2mqtt/test/state" {
				n++
			}
		}
		return n >= 2
	})
	if discoveryCount(fake) != first {
		t.Fatalf("discovery was published again moments after the first")
	}
}

func TestHomeAssistantBirthPublishesDiscoveryAgain(t *testing.T) {
	fake := newFakeClient()
	runManager(t, Options{
		Config:            testConfig(),
		Version:           "0.1.0",
		Snapshot:          func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient:         func(broker.Config) broker.Client { return fake },
		RetryDelay:        time.Millisecond,
		rediscoverHoldoff: -1,
	})
	waitFor(t, func() bool {
		return published(fake, "mac2mqtt/test/state") && fake.handler("homeassistant/status") != nil
	})
	first := discoveryCount(fake)
	fake.handler("homeassistant/status")(broker.Message{Topic: "homeassistant/status", Payload: []byte("online")})
	// Everything again: Home Assistant may have lost what it knew.
	waitFor(t, func() bool { return discoveryCount(fake) >= 2*first })
}

func TestFailedPublishKeepsTheConnection(t *testing.T) {
	var mu sync.Mutex
	failing := true
	fake := newFakeClient()
	fake.failPublish = func(topic string) error {
		mu.Lock()
		defer mu.Unlock()
		if failing && topic == "mac2mqtt/test/state" {
			return errors.New("publish timed out")
		}
		return nil
	}
	cs := &connections{}
	m := runManager(t, Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient: func(cfg broker.Config) broker.Client {
			cs.dial(cfg)
			return fake
		},
		RetryDelay: time.Millisecond,
	})
	waitFor(t, func() bool {
		return m.Status().Phase == PhaseOnline && strings.Contains(m.Status().LastError, "timed out")
	})
	mu.Lock()
	failing = false
	mu.Unlock()
	m.PublishNow()
	waitFor(t, func() bool { return published(fake, "mac2mqtt/test/state") })
	if n := cs.count(); n != 1 || fake.disconnectCount() != 0 {
		t.Errorf("a failed publish reconnected: %d connections, %d disconnects", n, fake.disconnectCount())
	}
	waitFor(t, func() bool { return m.Status().LastError == "" })
}

func TestRetryConnectsWithoutWaitingOutTheBackoff(t *testing.T) {
	cs := &connections{prepare: func(n int, c *fakeClient) {
		if n == 0 {
			c.failConnect = errors.New("network is unreachable")
		}
	}}
	m := runManager(t, Options{
		Config:     testConfig(),
		Version:    "0.1.0",
		Snapshot:   func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient:  cs.dial,
		RetryDelay: time.Hour,
	})
	waitFor(t, func() bool { return m.Status().Phase == PhaseError })
	m.Retry()
	waitFor(t, func() bool { return published(cs.get(1), "mac2mqtt/test/state") })
}

func TestParseControlPayloads(t *testing.T) {
	for _, value := range []string{"0", "42", " 100 "} {
		if _, err := parseVolume(value); err != nil {
			t.Errorf("parseVolume(%q): %v", value, err)
		}
	}
	for _, value := range []string{"-1", "101", "x", ""} {
		if _, err := parseVolume(value); err == nil {
			t.Errorf("parseVolume(%q) accepted invalid input", value)
		}
	}
	for _, value := range []string{"ON", "off", "true", "0"} {
		if _, err := parseMute(value); err != nil {
			t.Errorf("parseMute(%q): %v", value, err)
		}
	}
	if _, err := parseMute("maybe"); err == nil {
		t.Error("parseMute accepted invalid input")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for ok() == false {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestManagerLeavesOutDisabledGroups(t *testing.T) {
	fake := newFakeClient()
	cfg := testConfig()
	cfg.HomeAssistant.SetPublishes("media", false)
	mediaReads := 0
	var mu sync.Mutex
	m := New(Options{
		Config:   cfg,
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		Media: func(context.Context) *system.MediaInfo {
			mu.Lock()
			mediaReads++
			mu.Unlock()
			return &system.MediaInfo{State: "playing", Title: "Song"}
		},
		NewClient:  func(broker.Config) broker.Client { return fake },
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	waitFor(t, func() bool {
		for _, msg := range fake.messages() {
			if msg.topic == "mac2mqtt/test/state" {
				return true
			}
		}
		return false
	})
	cancel()
	<-done
	cleared := map[string]bool{}
	for _, msg := range fake.messages() {
		if strings.Contains(msg.topic, "now_playing") || strings.Contains(msg.topic, "media_state") || strings.HasPrefix(msg.topic, "mac2mqtt/test/media/") {
			if len(msg.body) != 0 {
				t.Errorf("disabled media published %s: %s", msg.topic, msg.body)
			}
			cleared[msg.topic] = true
		}
	}
	for _, topic := range []string{
		"homeassistant/sensor/mac2mqtt-test/now_playing/config",
		"homeassistant/sensor/mac2mqtt-test/media_state/config",
		"mac2mqtt/test/media/state",
		"mac2mqtt/test/media/attributes",
	} {
		if cleared[topic] == false {
			t.Errorf("%s was not cleared", topic)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if mediaReads != 0 {
		t.Errorf("read Now Playing %d times while media is disabled", mediaReads)
	}
}

func TestManagerControlsMedia(t *testing.T) {
	fake := newFakeClient()
	var mu sync.Mutex
	var commands []system.MediaCommand
	var seeks []float64
	var volumes []int
	var mutes []bool
	m := New(Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		Media: func(context.Context) *system.MediaInfo {
			return &system.MediaInfo{State: "playing", Title: "Song", Artist: "Artist", AppName: "Music", DurationSeconds: 200, PositionSeconds: 12}
		},
		MediaCommand: func(_ context.Context, c system.MediaCommand) error {
			mu.Lock()
			defer mu.Unlock()
			commands = append(commands, c)
			return nil
		},
		SeekMedia: func(_ context.Context, s float64) error {
			mu.Lock()
			defer mu.Unlock()
			seeks = append(seeks, s)
			return nil
		},
		SetVolume: func(_ context.Context, v int) error {
			mu.Lock()
			defer mu.Unlock()
			volumes = append(volumes, v)
			return nil
		},
		SetMuted: func(_ context.Context, muted bool) error {
			mu.Lock()
			defer mu.Unlock()
			mutes = append(mutes, muted)
			return nil
		},
		NewClient:  func(broker.Config) broker.Client { return fake },
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for _, topic := range []string{"media/command", "media/seek", "media/volume/set", "media/mute/set"} {
		topic := "mac2mqtt/test/" + topic
		waitFor(t, func() bool { return fake.handler(topic) != nil })
	}
	send := func(topic, payload string) {
		fake.handler("mac2mqtt/test/" + topic)(broker.Message{Topic: "mac2mqtt/test/" + topic, Payload: []byte(payload)})
	}
	send("media/command", "NEXT")
	send("media/command", "PLAY_PAUSE")
	send("media/seek", "42.5")
	send("media/volume/set", "0.42")
	send("media/mute/set", "mute")
	send("media/command", "EJECT")
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(commands) == 2 && len(seeks) == 1 && len(volumes) == 1 && len(mutes) == 1
	})
	mu.Lock()
	if commands[0] != system.MediaNext || commands[1] != system.MediaPlayPause || seeks[0] != 42.5 || volumes[0] != 42 || !mutes[0] {
		t.Errorf("commands %v, seeks %v, volumes %v, mutes %v", commands, seeks, volumes, mutes)
	}
	mu.Unlock()
	// The media player's one-field topics hold what plays and the volume.
	want := map[string]string{
		"mac2mqtt/test/media/title":     "Song",
		"mac2mqtt/test/media/artist":    "Artist",
		"mac2mqtt/test/media/duration":  "200",
		"mac2mqtt/test/media/volume":    "0.35",
		"mac2mqtt/test/media/mute":      "unmute",
		"mac2mqtt/test/media/mediatype": "music",
	}
	waitFor(t, func() bool {
		got := map[string]string{}
		for _, msg := range fake.messages() {
			got[msg.topic] = string(msg.body)
		}
		for topic, value := range want {
			if got[topic] != value {
				return false
			}
		}
		return true
	})
}

func TestManagerSystemCommandsNotificationsAndShortcuts(t *testing.T) {
	fake := newFakeClient()
	cfg := testConfig()
	cfg.HomeAssistant.SetPublishes("shortcuts", true)
	var mu sync.Mutex
	var got []string
	record := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s)
	}
	m := New(Options{
		Config:        cfg,
		Version:       "0.1.0",
		Snapshot:      func(context.Context) system.Snapshot { return testSnapshot() },
		SystemCommand: func(_ context.Context, c system.SystemCommand) error { record("system " + string(c)); return nil },
		Notify: func(_ context.Context, title, message string) error {
			record("notify " + title + "|" + message)
			return nil
		},
		Say:       func(_ context.Context, text string) error { record("say " + text); return nil },
		Shortcuts: func(context.Context) []string { return []string{"Morning"} },
		RunShortcut: func(_ context.Context, name, input string) error {
			record("shortcut " + name + "|" + input)
			return nil
		},
		NewClient:  func(broker.Config) broker.Client { return fake },
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for _, topic := range []string{"system/command", "notify", "say", "shortcut/run"} {
		topic := "mac2mqtt/test/" + topic
		waitFor(t, func() bool { return fake.handler(topic) != nil })
	}
	send := func(topic, payload string) {
		fake.handler("mac2mqtt/test/" + topic)(broker.Message{Topic: "mac2mqtt/test/" + topic, Payload: []byte(payload)})
	}
	send("system/command", "LOCK")
	send("system/command", "REBOOT")
	send("notify", "Laundry is done")
	send("notify", `{"title":"Door","message":"Front door opened"}`)
	send("say", "Hello")
	send("shortcut/run", "Morning")
	send("shortcut/run", `{"name":"Morning","input":"text"}`)
	want := []string{"system LOCK", "notify |Laundry is done", "notify Door|Front door opened", "say Hello", "shortcut Morning|", "shortcut Morning|text"}
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == len(want)
	})
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %q, want %q", got, want)
	}
	mu.Unlock()
	// Discovery follows the subscriptions, which the commands above used.
	waitFor(t, func() bool {
		for _, msg := range fake.messages() {
			if msg.topic == "homeassistant/select/mac2mqtt-test/run_shortcut/config" && strings.Contains(string(msg.body), "Morning") {
				return true
			}
		}
		return false
	})
	mu.Lock()
}

func TestManagerPublishesActivityChanges(t *testing.T) {
	fake := newFakeClient()
	var mu sync.Mutex
	activity := system.Activity{}
	cfg := testConfig()
	cfg.Reporting.IntervalSeconds = 3600 // only a change publishes again
	m := New(Options{
		Config:   cfg,
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		Activity: func() system.Activity {
			mu.Lock()
			defer mu.Unlock()
			return activity
		},
		NewClient:  func(broker.Config) broker.Client { return fake },
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	states := func() int {
		n := 0
		for _, msg := range fake.messages() {
			if msg.topic == "mac2mqtt/test/state" {
				n++
			}
		}
		return n
	}
	waitFor(t, func() bool { return states() == 1 })
	mu.Lock()
	activity.CameraInUse = true
	mu.Unlock()
	// The camera turning on is published without waiting for the interval.
	waitFor(t, func() bool { return states() >= 2 })
}

func TestSameMediaIgnoresALiveStreamsGrowingDuration(t *testing.T) {
	a := &system.MediaInfo{State: "playing", Title: "Live", DurationSeconds: 3600}
	b := &system.MediaInfo{State: "playing", Title: "Live", DurationSeconds: 3603}
	if !sameMedia(a, b) {
		t.Error("a few seconds more of a live stream counted as a change")
	}
	b.DurationSeconds = 200
	if sameMedia(a, b) {
		t.Error("another duration did not count as a change")
	}
}

func TestConnectingACameraPublishesItsEntity(t *testing.T) {
	fake := newFakeClient()
	var mu sync.Mutex
	activity := system.Activity{}
	cfg := testConfig()
	cfg.Reporting.IntervalSeconds = 3600
	runManager(t, Options{
		Config:   cfg,
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		Activity: func() system.Activity {
			mu.Lock()
			defer mu.Unlock()
			return activity
		},
		NewClient:  func(broker.Config) broker.Client { return fake },
		RetryDelay: time.Millisecond,
	})
	camera := "homeassistant/binary_sensor/mac2mqtt-test/camera_in_use/config"
	waitFor(t, func() bool { return published(fake, "mac2mqtt/test/state") })
	if published(fake, camera) {
		// Only cleared, as an entity that is not published.
		for _, msg := range fake.messages() {
			if msg.topic == camera && len(msg.body) > 0 {
				t.Fatal("a Mac without a camera published camera_in_use")
			}
		}
	}
	mu.Lock()
	activity.HasCamera = true
	mu.Unlock()
	waitFor(t, func() bool {
		for _, msg := range fake.messages() {
			if msg.topic == camera && len(msg.body) > 0 {
				return true
			}
		}
		return false
	})
}

func TestManagerSaysOfflineAsTheMacSleepsAndOnlineAsItWakes(t *testing.T) {
	fake := newFakeClient()
	m := New(Options{
		Config:    testConfig(),
		Version:   "0.1.0",
		Snapshot:  func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient: func(broker.Config) broker.Client { return fake },
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	waitFor(t, func() bool { return m.Status().Phase == PhaseOnline && m.Status().Published > 0 })

	// The wait is a guard against a hang: Suspend returns once it is said.
	m.Suspend(time.Minute)
	availability := func() []string {
		var out []string
		for _, msg := range fake.messages() {
			if msg.topic == "mac2mqtt/test/availability" {
				out = append(out, string(msg.body))
			}
		}
		return out
	}
	if got := availability(); got[len(got)-1] != "offline" {
		t.Fatalf("availability after Suspend = %q, want offline last", got)
	}
	if fake.disconnectCount() != 0 {
		t.Fatal("Suspend dropped the connection")
	}

	// Waking publishes the state, which says the Mac is back first.
	before := len(fake.messages())
	m.PublishNow()
	waitFor(t, func() bool {
		msgs := fake.messages()
		return len(msgs) >= before+2 && msgs[len(msgs)-1].topic == "mac2mqtt/test/state"
	})
	msgs := fake.messages()
	if back := msgs[before]; back.topic != "mac2mqtt/test/availability" || string(back.body) != "online" {
		t.Errorf("first message on waking = %s %q, want availability online", back.topic, back.body)
	}
}

// The Volume and Mute entities follow the output sound plays through: a
// monitor over HDMI has no volume control, so they leave Home Assistant,
// and come back with the Mac mini's own speakers, whose commands work then.
func TestVolumeEntitiesFollowWhetherTheOutputHasAVolumeControl(t *testing.T) {
	fake := newFakeClient()
	var mu sync.Mutex
	snapshot := testSnapshot()
	volumes := make(chan int, 1)
	m := runManager(t, Options{
		Config:  testConfig(),
		Version: "0.1.0",
		Snapshot: func(context.Context) system.Snapshot {
			mu.Lock()
			defer mu.Unlock()
			return snapshot
		},
		NewClient:  func(broker.Config) broker.Client { return fake },
		SetVolume:  func(_ context.Context, v int) error { volumes <- v; return nil },
		RetryDelay: 10 * time.Millisecond,
	})
	volumeConfig := "homeassistant/number/mac2mqtt-test/volume/config"
	volumeSet := "mac2mqtt/test/volume/set"
	setAudio := func(audio *system.AudioState) {
		mu.Lock()
		snapshot.Audio = audio
		mu.Unlock()
		m.PublishNow()
	}

	// The Mac mini's speakers have a volume control.
	waitFor(t, func() bool {
		body, ok := lastBody(fake, volumeConfig)
		return ok && len(body) > 0 && fake.handler(volumeSet) != nil
	})

	// Sound moves to the monitor, which has none.
	setAudio(nil)
	waitFor(t, func() bool {
		body, ok := lastBody(fake, volumeConfig)
		return ok && len(body) == 0
	})

	// And back to the speakers.
	setAudio(&system.AudioState{Volume: 35})
	waitFor(t, func() bool {
		body, ok := lastBody(fake, volumeConfig)
		return ok && len(body) > 0
	})
	handler := fake.handler(volumeSet)
	if handler == nil {
		t.Fatal("the volume command topic is not subscribed after the output gained a volume control")
	}
	handler(broker.Message{Topic: volumeSet, Payload: []byte("42")})
	waitFor(t, func() bool { return len(volumes) == 1 && <-volumes == 42 })
}

// The media player's volume slider follows the output as the Volume entity
// does: an output with no volume control leaves no value of the last output's
// in the retained topic the MQTT Media Player integration reads.
func TestMediaVolumeIsClearedWithoutAVolumeControl(t *testing.T) {
	fake := newFakeClient()
	var mu sync.Mutex
	snapshot := testSnapshot()
	media := &system.MediaInfo{State: "playing", Title: "Song"}
	m := runManager(t, Options{
		Config:  testConfig(),
		Version: "0.1.0",
		Snapshot: func(context.Context) system.Snapshot {
			mu.Lock()
			defer mu.Unlock()
			return snapshot
		},
		Media:      func(context.Context) *system.MediaInfo { return media },
		NewClient:  func(broker.Config) broker.Client { return fake },
		RetryDelay: 10 * time.Millisecond,
	})
	volumeTopic := "mac2mqtt/test/media/volume"
	muteTopic := "mac2mqtt/test/media/mute"
	setAudio := func(audio *system.AudioState) {
		mu.Lock()
		snapshot.Audio = audio
		mu.Unlock()
		m.PublishNow()
	}

	waitFor(t, func() bool {
		body, ok := lastBody(fake, volumeTopic)
		return ok && string(body) == "0.35"
	})

	// Sound moves to the monitor, which has none.
	setAudio(nil)
	waitFor(t, func() bool {
		volume, ok := lastMessage(fake, volumeTopic)
		if !ok || len(volume.body) != 0 || !volume.retain {
			return false
		}
		mute, ok := lastMessage(fake, muteTopic)
		return ok && len(mute.body) == 0 && mute.retain
	})

	// And back to the speakers.
	setAudio(&system.AudioState{Volume: 35})
	waitFor(t, func() bool {
		body, ok := lastBody(fake, volumeTopic)
		return ok && string(body) == "0.35"
	})
}

func TestManagerOffersAndSetsTheAudioOutput(t *testing.T) {
	fake := newFakeClient()
	var mu sync.Mutex
	var chosen []string
	m := New(Options{
		Config:    testConfig(),
		Version:   "0.1.0",
		Snapshot:  func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient: func(broker.Config) broker.Client { return fake },
		Activity: func() system.Activity {
			return system.Activity{Output: "Speakers", Outputs: "Speakers\nAirPods Pro"}
		},
		SetOutput: func(_ context.Context, name string) error {
			mu.Lock()
			defer mu.Unlock()
			chosen = append(chosen, name)
			return nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	topic := "mac2mqtt/test/output/set"
	// The command's topic is subscribed before discovery publishes: wait
	// for the select's discovery too.
	var config map[string]any
	waitFor(t, func() bool {
		for _, msg := range fake.messages() {
			if strings.Contains(msg.topic, "/audio_output/config") {
				if err := json.Unmarshal(msg.body, &config); err != nil {
					t.Fatal(err)
				}
				return fake.handler(topic) != nil
			}
		}
		return false
	})
	if options, _ := config["options"].([]any); len(options) != 2 || options[1] != "AirPods Pro" {
		t.Errorf("audio output options = %v", config["options"])
	}

	fake.handler(topic)(broker.Message{Topic: topic, Payload: []byte("AirPods Pro")})
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(chosen) == 1 && chosen[0] == "AirPods Pro"
	})
}

func TestTestConnectionLeavesTheReportingConnectionAlone(t *testing.T) {
	var got broker.Config
	fake := newFakeClient()
	cfg := testConfig()
	err := TestConnection(context.Background(), cfg, func(c broker.Config) broker.Client { got = c; return fake })
	if err != nil {
		t.Fatal(err)
	}
	if got.ClientID == cfg.Broker.ClientID || got.WillTopic != "" {
		t.Errorf("test client = %+v: it must not take the reporting one's ID, nor have a will", got)
	}
	if fake.disconnectCount() != 1 {
		t.Error("the test connection stays open")
	}
	fake.failConnect = errors.New("not authorized")
	if err := TestConnection(context.Background(), cfg, func(broker.Config) broker.Client { return fake }); err == nil {
		t.Error("a refused connection tests fine")
	}
}

func TestManagerLocksAndUnlocksTheScreen(t *testing.T) {
	fake := newFakeClient()
	codes := make(chan string, 2)
	commands := make(chan system.SystemCommand, 1)
	// Every error the statuses reported: the command worker and the
	// connection's loop report theirs from two goroutines, so the last
	// status may be either's.
	var mu sync.Mutex
	var reported []string
	m := New(Options{
		Config:   testConfig(),
		Version:  "0.1.0",
		Snapshot: func(context.Context) system.Snapshot { return testSnapshot() },
		NewClient: func(broker.Config) broker.Client {
			return fake
		},
		OnStatus: func(s Status) {
			mu.Lock()
			defer mu.Unlock()
			reported = append(reported, s.LastError)
		},
		SystemCommand: func(_ context.Context, c system.SystemCommand) error { commands <- c; return nil },
		UnlockScreen: func(_ context.Context, code string) error {
			codes <- code
			return errors.New("wrong PIN")
		},
		RetryDelay: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	const topic = "mac2mqtt/test/screen/set"
	waitFor(t, func() bool { return fake.handler(topic) != nil && len(fake.messages()) > 0 })
	handler := fake.handler(topic)

	// One sent before is kept by the broker and sent again on connect: it
	// must not unlock the Mac.
	handler(broker.Message{Topic: topic, Payload: []byte(`{"action":"UNLOCK","code":"1111"}`), Retained: true})
	handler(broker.Message{Topic: topic, Payload: []byte(`{"action":"UNLOCK","code":"2468"}`)})
	if code := <-codes; code != "2468" {
		t.Errorf("unlocked with %q", code)
	}
	handler(broker.Message{Topic: topic, Payload: []byte(`{"action":"LOCK","code":null}`)})
	if c := <-commands; c != system.CommandLock {
		t.Errorf("command = %v", c)
	}
	select {
	case code := <-codes:
		t.Errorf("unlocked again with %q", code)
	default:
	}
	handler(broker.Message{Topic: topic, Payload: []byte(`{"action":"OPEN","code":"9753"}`)})
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(reported, func(e string) bool { return strings.Contains(e, "OPEN") })
	})
	mu.Lock()
	defer mu.Unlock()
	for _, e := range reported {
		if strings.Contains(e, "9753") {
			t.Errorf("an error shows the PIN: %q", e)
		}
	}
}
