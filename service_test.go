package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"github.com/ThingsPanel/thingspanel-connector-tplink-kasa-local/internal/fixture"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newFixture(t *testing.T, milli bool) (*fixture.Device, string) {
	t.Helper()
	d, e := fixture.Start("127.0.0.1:0", milli)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(d.Close)
	_, p, e := net.SplitHostPort(d.Listener.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	return d, p
}
func voucher() map[string]any {
	return map[string]any{"host": "127.0.0.1", "legacy_authorized": true, "expected_mac": "AA:BB:CC:DD:EE:FF", "interval_seconds": 10, "timeout_seconds": 3}
}
func config(t *testing.T) pollConfig {
	t.Helper()
	c, e := parseConfig(voucher())
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func allowed() []*net.IPNet { a, _ := parseAllowCIDRs("127.0.0.1/32"); return a }
func TestOldAndMilliFrames(t *testing.T) {
	for _, milli := range []bool{false, true} {
		d, p := newFixture(t, milli)
		s, e := poll(context.Background(), config(t), allowed(), p, time.Now())
		if e != nil || len(s) != 1 || s[0].Err != nil || s[0].ID != fixture.MAC {
			t.Fatal("legacy poll", s, e)
		}
		expect := float64(0)
		if milli {
			expect = -32
		}
		for k, v := range map[string]float64{"output": 0, "active_power": expect, "current": .218, "voltage": 230.5, "energy": 1.234} {
			n, ok := s[0].Values[k].(float64)
			if !ok || math.Abs(n-v) > 1e-9 {
				t.Fatal(k, n, v)
			}
		}
		if d.Calls.Load() != 2 || d.Writes.Load() != 0 {
			t.Fatal("read-only wire commands mismatch")
		}
	}
}
func TestFrameBoundsAndReadOnly(t *testing.T) {
	f := frameFor([]byte("sample"))
	if binary.BigEndian.Uint32(f[:4]) != 6 {
		t.Fatal("frame length")
	}
	b, e := decodeFrame(bytes.NewReader(f))
	if e != nil || string(b) != "sample" {
		t.Fatal("frame round trip", e)
	}
	for _, x := range [][]byte{{}, {0, 0, 0, 0}, {0, 1, 0, 1}, {0, 0, 0, 5, 1}} {
		if _, e := decodeFrame(bytes.NewReader(x)); e == nil {
			t.Fatal("invalid frame accepted")
		}
	}
	if _, e := request(context.Background(), "127.0.0.1:1", "unsupported"); e == nil {
		t.Fatal("unallowlisted command")
	}
}
func TestFaultsModelAndStrictZero(t *testing.T) {
	d, p := newFixture(t, false)
	c := config(t)
	for _, n := range []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} {
		d.Fault.Store(n)
		s, e := poll(context.Background(), c, allowed(), p, time.Now())
		if e == nil && (len(s) != 1 || s[0].Err == nil) {
			t.Fatal("invalid data accepted", n, s)
		}
	}
	d.Fault.Store(0)
	if s, e := poll(context.Background(), c, allowed(), p, time.Now()); e != nil || s[0].Err != nil {
		t.Fatal("recovery", s, e)
	}
	s := sample{Values: map[string]any{}}
	m := map[string]any{"power_mw": float64(0), "current_ma": float64(0), "voltage_mv": float64(0), "total_wh": float64(0)}
	if e := readFields(&s, m); e != nil || s.Values["active_power"] != float64(0) {
		t.Fatal("zero not preserved", e)
	}
}
func TestScopeAndIdentity(t *testing.T) {
	for _, host := range []string{"http://localhost", "169.254.169.254", "127.0.0.1:9999", "localhost/path", "224.0.0.1"} {
		v := voucher()
		v["host"] = host
		if _, e := parseConfig(v); e == nil {
			t.Fatal("invalid host", host)
		}
	}
	v := voucher()
	delete(v, "legacy_authorized")
	if _, e := parseConfig(v); e == nil {
		t.Fatal("legacy opt-in missing")
	}
	v = voucher()
	v["password"] = "x"
	if _, e := parseConfig(v); e == nil {
		t.Fatal("pretended auth")
	}
	if _, e := parseAllowCIDRs("0.0.0.0/0"); e == nil {
		t.Fatal("allow-all")
	}
	d, p := newFixture(t, false)
	c := config(t)
	a, _ := parseAllowCIDRs("192.0.2.10/32")
	if _, e := poll(context.Background(), c, a, p, time.Now()); e == nil || d.Calls.Load() != 0 {
		t.Fatal("unauthorized target reached")
	}
	c.ExpectedMAC = "112233445566"
	if _, e := poll(context.Background(), c, allowed(), p, time.Now()); e == nil || d.Calls.Load() != 1 {
		t.Fatal("different device not denied")
	}
}
func discovery(t *testing.T, h *handler) sdk.DiscoveredDevice {
	t.Helper()
	res, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(voucher()), Page: 1, PageSize: 10})
	if e != nil || res.Total != 1 || len(res.List) != 1 {
		t.Fatal("discovery", res, e)
	}
	d := res.List[0]
	var cfg map[string]any
	_ = json.Unmarshal([]byte(d.ProtocolConfig), &cfg)
	if len(cfg) != 2 || cfg["device_number"] != d.DeviceNumber || cfg["remote_id"] != fixture.MAC {
		t.Fatal("discovery identity", cfg)
	}
	return d
}
func bindingCfg(t *testing.T, d sdk.DiscoveredDevice) map[string]any {
	t.Helper()
	v := voucher()
	var cfg map[string]any
	if e := json.Unmarshal([]byte(d.ProtocolConfig), &cfg); e != nil {
		t.Fatal(e)
	}
	for k, x := range cfg {
		v[k] = x
	}
	return v
}
func TestSDKBindingLifecycle(t *testing.T) {
	device, p := newFixture(t, false)
	h := newHandler(sdk.ConnectorInfo{})
	h.port = p
	defer h.clearBindings()
	d := discovery(t, h)
	if discovery(t, h).DeviceNumber != d.DeviceNumber || device.Calls.Load() != 2 {
		t.Fatal("cache identity")
	}
	cfg := bindingCfg(t, d)
	ctx := context.Background()
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "platform-one", AccessToken: "fake", DeviceConfig: cfg}); e != nil {
		t.Fatal(e)
	}
	var statuses []bool
	var tokens []string
	h.publishOverride = func(id, tok string, m map[string]any, online bool) error {
		if id != "platform-one" {
			t.Fatal("platform identity")
		}
		if online && m["active_power"] != float64(0) {
			t.Fatal("missing zero")
		}
		statuses = append(statuses, online)
		tokens = append(tokens, tok)
		return nil
	}
	h.runJob(ctx, h.jobs()[0])
	h.runJob(ctx, h.jobs()[0])
	if len(statuses) != 1 || !statuses[0] {
		t.Fatal(statuses)
	}
	stale := h.jobs()[0]
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "platform-one", AccessToken: "rotated", DeviceConfig: cfg}); e != nil {
		t.Fatal(e)
	}
	h.runJob(ctx, stale)
	if len(tokens) != 1 {
		t.Fatal("stale binding")
	}
	h.runJob(ctx, h.jobs()[0])
	if tokens[1] != "rotated" {
		t.Fatal(tokens)
	}
	state, _ := h.stateFor(config(t))
	state.mu.Lock()
	state.next = time.Time{}
	state.mu.Unlock()
	device.Fault.Store(6)
	h.runJob(ctx, h.jobs()[0])
	if statuses[2] {
		t.Fatal("bad measurement online")
	}
	device.Fault.Store(0)
	state.mu.Lock()
	state.next = time.Time{}
	state.mu.Unlock()
	h.runJob(ctx, h.jobs()[0])
	if !statuses[3] {
		t.Fatal("no recovery")
	}
	_ = h.OnDeviceDelete(ctx, sdk.DeviceDeleteRequest{DeviceID: "platform-one"})
	if len(h.jobs()) != 0 {
		t.Fatal("unbind")
	}
	bad := clone(cfg)
	bad["device_number"] = "svc-assigned"
	if h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "bad", AccessToken: "fake", DeviceConfig: bad}) == nil {
		t.Fatal("wrong identity accepted")
	}
}
func TestActualSDKHTTPAndMockManagement(t *testing.T) {
	_, p := newFixture(t, true)
	var access any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer runtime-only" {
			w.WriteHeader(403)
			return
		}
		a := []any{}
		if access != nil {
			a = append(a, access)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": a})
	}))
	defer backend.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "tplink-kasa-local", InstanceID: "fake", RuntimeToken: "runtime-only", BackendURL: backend.URL}
	h := newHandler(info)
	h.port = p
	defer h.clearBindings()
	server := sdk.NewServer(info, h)
	srv := httptest.NewServer(server)
	defer srv.Close()
	for route, needle := range map[string]string{"/health": "ok", "/api/v1/form/config": "legacy_authorized", "/api/v1/form/config?form_type=CFG": "device_number", "/api/v1/plugin/device/list?voucher=" + url.QueryEscape(marshal(voucher())) + "&page=1&page_size=10": "device_number"} {
		r, e := http.Get(srv.URL + route)
		if e != nil {
			t.Fatal(e)
		}
		var obj any
		_ = json.NewDecoder(r.Body).Decode(&obj)
		r.Body.Close()
		if r.StatusCode != 200 || !strings.Contains(marshal(obj), needle) {
			t.Fatal("SDK route", route)
		}
	}
	r, e := http.Post(srv.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"id","command":{"set":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	if r.StatusCode >= 200 && r.StatusCode < 300 {
		t.Fatal("command accepted")
	}
	d := discovery(t, h)
	access = map[string]any{"voucher": marshal(voucher()), "devices": []any{map[string]any{"id": "platform-one", "device_number": "svc-namespaced", "protocol_config": d.ProtocolConfig, "voucher": marshal(map[string]any{"username": "token"})}}}
	if e := reconcileOnce(context.Background(), server.Platform(), h); e != nil {
		t.Fatal(e)
	}
	cfg, tok := h.snapshot()
	if cfg["platform-one"]["device_number"] != d.DeviceNumber || tok["platform-one"] != "token" {
		t.Fatal("bad binding identity")
	}
	access = nil
	if e := reconcileOnce(context.Background(), server.Platform(), h); e != nil || len(h.jobs()) != 0 {
		t.Fatal("reconcile unbind", e)
	}
}
