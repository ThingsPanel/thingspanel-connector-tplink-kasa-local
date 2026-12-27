package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type pollConfig struct {
	Host, ExpectedMAC               string
	LegacyAuthorized                bool
	IntervalSeconds, TimeoutSeconds int
}
type sample struct {
	ID, Name string
	Values   map[string]any
	Observed time.Time
	Err      error
}
type pollError struct {
	reason     string
	retryAfter time.Duration
}

func (e *pollError) Error() string { return e.reason }

var macPattern = regexp.MustCompile("^[0-9a-f]{12}$")
var modelPattern = regexp.MustCompile(`^HS110(?:\([A-Z0-9-]{2,8}\))?$`)
var hostPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)

func normalizeMAC(s string) string {
	return strings.ToLower(strings.NewReplacer(":", "", "-", "").Replace(s))
}
func validMAC(s string) bool {
	return macPattern.MatchString(s) && s != "000000000000" && s != "ffffffffffff"
}
func seconds(v map[string]any, key string, d, min, max int) (int, error) {
	raw, ok := v[key]
	if !ok || raw == nil {
		return d, nil
	}
	var n int
	switch x := raw.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < float64(min) || x > float64(max) {
			return 0, errors.New("invalid interval")
		}
		n = int(x)
	case int:
		n = x
	case string:
		i, e := strconv.Atoi(x)
		if e != nil {
			return 0, errors.New("invalid interval")
		}
		n = i
	default:
		return 0, errors.New("invalid interval")
	}
	if n < min || n > max {
		return 0, errors.New("interval outside bounds")
	}
	return n, nil
}
func parseConfig(v map[string]any) (pollConfig, error) {
	c := pollConfig{Host: value(v, "host"), ExpectedMAC: normalizeMAC(value(v, "expected_mac"))}
	c.LegacyAuthorized, _ = v["legacy_authorized"].(bool)
	if !c.LegacyAuthorized {
		return c, errors.New("explicit legacy authorized isolated-network consent required")
	}
	if c.Host == "" || len(c.Host) > 253 || strings.ContainsAny(c.Host, "/\\?#@%[]\r\n\t ") {
		return c, errors.New("host must be device hostname or raw IP only")
	}
	if ip := net.ParseIP(c.Host); ip == nil && !hostPattern.MatchString(c.Host) {
		return c, errors.New("invalid hostname")
	} else if ip != nil && blockedAddress(ip) {
		return c, errors.New("invalid address")
	}
	if c.ExpectedMAC != "" && !validMAC(c.ExpectedMAC) {
		return c, errors.New("invalid expected MAC")
	}
	// Legacy protocol has no authentication: reject misleading credentials.
	for _, k := range []string{"username", "password", "token", "auth_token", "auth_password"} {
		if value(v, k) != "" {
			return c, errors.New("credentials unsupported for this legacy transport")
		}
	}
	var e error
	if c.IntervalSeconds, e = seconds(v, "interval_seconds", 30, 10, 86400); e != nil {
		return c, e
	}
	if c.TimeoutSeconds, e = seconds(v, "timeout_seconds", 8, 1, 30); e != nil {
		return c, e
	}
	return c, nil
}
func groupKey(c pollConfig) string {
	b, _ := json.Marshal(c)
	v := sha256.Sum256(b)
	return hex.EncodeToString(v[:])
}
func deviceNumber(_ pollConfig, id string) string {
	v := sha256.Sum256([]byte("tplink-kasa-local\x00" + id))
	return "kasa-" + hex.EncodeToString(v[:12])
}
func blockedAddress(ip net.IP) bool {
	return ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
}
func parseAllowCIDRs(s string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, v := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		_, n, e := net.ParseCIDR(v)
		if e != nil {
			return nil, errors.New("invalid CIDR")
		}
		bits, _ := n.Mask.Size()
		if bits == 0 {
			return nil, errors.New("universal CIDR forbidden")
		}
		out = append(out, n)
	}
	return out, nil
}
func allowedAddress(ip net.IP, nets []*net.IPNet) bool {
	if blockedAddress(ip) {
		return false
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
func resolve(ctx context.Context, host string, nets []*net.IPNet) (net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if allowedAddress(ip, nets) {
			return ip, nil
		}
		return nil, errors.New("destination forbidden")
	}
	ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
	if e != nil || len(ips) == 0 {
		return nil, errors.New("host resolve failed")
	}
	for _, i := range ips {
		if !allowedAddress(i.IP, nets) {
			return nil, errors.New("destination forbidden")
		}
	}
	return ips[0].IP, nil
}

// Fixed request identifiers; never accept arbitrary protocol JSON from tenant config.
const sysRequest = `{"system":{"get_sysinfo":null}}`
const energyRequest = `{"emeter":{"get_realtime":null}}`
const maxFrame = 64 << 10

func frameFor(payload []byte) []byte {
	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(payload)))
	previous := byte(171)
	for n, b := range payload {
		previous = b ^ previous
		out[4+n] = previous
	}
	return out
}
func decodeFrame(r io.Reader) ([]byte, error) {
	h := make([]byte, 4)
	if _, e := io.ReadFull(r, h); e != nil {
		return nil, errors.New("short frame header")
	}
	n := binary.BigEndian.Uint32(h)
	if n == 0 || n > maxFrame {
		return nil, errors.New("invalid frame length")
	}
	payload := make([]byte, int(n))
	if _, e := io.ReadFull(r, payload); e != nil {
		return nil, errors.New("short frame body")
	}
	previous := byte(171)
	for i, b := range payload {
		payload[i] = b ^ previous
		previous = b
	}
	return payload, nil
}
func request(ctx context.Context, addr string, cmd string) (map[string]any, error) {
	if cmd != sysRequest && cmd != energyRequest {
		return nil, errors.New("read-only command denied")
	}
	conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if e != nil {
		return nil, errors.New("legacy transport unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, errors.New("deadline required")
	}
	if e := conn.SetDeadline(deadline); e != nil {
		return nil, errors.New("deadline error")
	}
	buf := bytes.NewReader(frameFor([]byte(cmd)))
	if _, e := io.Copy(conn, buf); e != nil {
		return nil, errors.New("request failed")
	}
	body, e := decodeFrame(conn)
	if e != nil {
		return nil, e
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var obj map[string]any
	if dec.Decode(&obj) != nil || obj == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid response JSON")
	}
	return obj, nil
}
func asMap(x any) map[string]any { m, _ := x.(map[string]any); return m }
func number(x any) (float64, bool) {
	switch v := x.(type) {
	case json.Number:
		f, e := v.Float64()
		return f, e == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	default:
		return 0, false
	}
}
func checkedResult(obj map[string]any, namespace, method string) (map[string]any, error) {
	m := asMap(asMap(obj[namespace])[method])
	if m == nil {
		return nil, errors.New("missing protocol response")
	}
	code, ok := number(m["err_code"])
	if !ok || code != 0 {
		return nil, errors.New("device rejected read request")
	}
	return m, nil
}
func readFields(s *sample, m map[string]any) error {
	// Presence, not nonzero, selects newer milli/Wh fields. If both present and inconsistent reject.
	for _, f := range []struct {
		key, base, milli string
		positive         bool
	}{
		{"active_power", "power", "power_mw", false}, {"current", "current", "current_ma", true}, {"voltage", "voltage", "voltage_mv", true}, {"energy", "total", "total_wh", true},
	} {
		raw, present := m[f.milli]
		var v float64
		var ok bool
		if present {
			v, ok = number(raw)
			if !ok {
				return errors.New("invalid scaled measurement")
			}
			v /= 1000
			if base, exists := m[f.base]; exists {
				b, valid := number(base)
				if !valid || math.Abs(v-b) > .001 {
					return errors.New("conflicting source measurements")
				}
			}
		} else {
			v, ok = number(m[f.base])
			if !ok {
				return errors.New("missing or invalid measurement")
			}
		}
		if f.positive && v < 0 {
			return errors.New("negative nonnegative field")
		}
		s.Values[f.key] = v
	}
	return nil
}
func poll(ctx context.Context, c pollConfig, nets []*net.IPNet, port string, now time.Time) ([]sample, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	ip, e := resolve(ctx, c.Host, nets)
	if e != nil {
		return nil, e
	}
	addr := net.JoinHostPort(ip.String(), port) // resolve once and pin the same authorized address for both read requests
	raw, e := request(ctx, addr, sysRequest)
	if e != nil {
		return nil, e
	}
	sys, e := checkedResult(raw, "system", "get_sysinfo")
	if e != nil {
		return nil, e
	}
	model, _ := sys["model"].(string)
	if !modelPattern.MatchString(model) {
		return nil, errors.New("only verified HS110 legacy single plug model family")
	}
	feature, _ := sys["feature"].(string)
	ene := false
	for _, f := range strings.Split(feature, ":") {
		if f == "ENE" {
			ene = true
		}
	}
	if !ene {
		return nil, errors.New("meter capability missing")
	}
	if children, exists := sys["children"]; exists {
		list, ok := children.([]any)
		if !ok || len(list) > 0 {
			return nil, errors.New("multi-plug device not covered")
		}
	}
	if n, exists := sys["child_num"]; exists {
		num, ok := number(n)
		if !ok || num != 0 {
			return nil, errors.New("multi-plug device not covered")
		}
	}
	macRaw, _ := sys["mac"].(string)
	mac := normalizeMAC(macRaw)
	if !validMAC(mac) || (c.ExpectedMAC != "" && mac != c.ExpectedMAC) {
		return nil, errors.New("device MAC mismatch")
	}
	relay, ok := number(sys["relay_state"])
	if !ok || (relay != 0 && relay != 1) {
		return nil, errors.New("invalid relay state")
	}
	raw, e = request(ctx, addr, energyRequest)
	if e != nil {
		return nil, e
	}
	met, e := checkedResult(raw, "emeter", "get_realtime")
	if e != nil {
		return nil, e
	}
	s := sample{ID: mac, Name: fmt.Sprintf("TP-Link %s", model), Values: map[string]any{"output": relay}, Observed: now.UTC()}
	if e = readFields(&s, met); e != nil {
		s.Err = e
		s.Values = nil
	}
	return []sample{s}, nil
}
