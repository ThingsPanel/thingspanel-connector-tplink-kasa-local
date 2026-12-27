// Derived from approved P001 wire integration test, adapted for legacy Kasa.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

// Optional local broker test. No production broker, containers, or platform used.
// The broker accepts local anonymous connections; this checks the MQTT wire
// payload and status only, not a ThingsPanel broker authorization policy.
func TestLocalMQTTBroker(t *testing.T) {
	path, err := exec.LookPath("mosquitto")
	if err != nil {
		t.Skip("local mosquitto unavailable")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "mosquitto.conf")
	if err = os.WriteFile(file, []byte(fmt.Sprintf("listener %d 127.0.0.1\nallow_anonymous true\npersistence false\n", port)), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-c", file)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("local broker not ready")
		}
		time.Sleep(25 * time.Millisecond)
	}
	broker := "tcp://" + addr
	received := make(chan string, 10)
	sub := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetClientID("tp819-local-test-subscriber").SetAutoReconnect(false))
	ct := sub.Connect()
	if !ct.WaitTimeout(3*time.Second) || ct.Error() != nil {
		t.Fatal("subscriber connect")
	}
	defer sub.Disconnect(100)
	st := sub.Subscribe("devices/#", 1, func(_ mqtt.Client, m mqtt.Message) { received <- m.Topic() + " " + string(m.Payload()) })
	if !st.WaitTimeout(3*time.Second) || st.Error() != nil {
		t.Fatal("subscriber failed")
	}
	_, fixturePort := newFixture(t, false)
	h := newHandler(sdk.ConnectorInfo{MQTTBroker: broker})
	h.port = fixturePort
	defer h.clearBindings()
	if err = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "local-device", AccessToken: "fake-device-token", DeviceConfig: bindingCfg(t, discovery(t, h))}); err != nil {
		t.Fatal(err)
	}
	h.runJob(context.Background(), h.jobs()[0])
	got := map[string]bool{}
	for len(got) < 2 {
		select {
		case msg := <-received:
			if strings.HasPrefix(msg, `devices/telemetry `) && strings.Contains(msg, `"active_power":0`) && strings.Contains(msg, `"observed_at"`) {
				got["telemetry"] = true
			}
			if msg == "devices/status/local-device 1" {
				got["online"] = true
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("missing telemetry/status: %v", got)
		}
	}
}
