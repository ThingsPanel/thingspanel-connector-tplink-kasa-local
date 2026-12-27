// Synthetic legacy HS110 fixture. It accepts exactly two read requests.
package fixture

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const MAC = "aabbccddeeff"

type Device struct {
	Milli    bool
	MACAddr  string
	Fault    atomic.Int64
	Writes   atomic.Int64
	Calls    atomic.Int64
	Listener net.Listener
	wg       sync.WaitGroup
}

func Start(addr string, milli bool) (*Device, error) { return StartWithMAC(addr, milli, MAC) }
func StartWithMAC(addr string, milli bool, mac string) (*Device, error) {
	l, e := net.Listen("tcp", addr)
	if e != nil {
		return nil, e
	}
	d := &Device{Milli: milli, Listener: l, MACAddr: mac}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			d.wg.Add(1)
			go func() { defer d.wg.Done(); d.handle(c) }()
		}
	}()
	return d, nil
}
func (d *Device) Close() { d.Listener.Close(); d.wg.Wait() }
func (d *Device) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	d.Calls.Add(1)
	var h [4]byte
	if _, e := io.ReadFull(c, h[:]); e != nil {
		return
	}
	n := binary.BigEndian.Uint32(h[:])
	if n == 0 || n > 65536 {
		return
	}
	raw := make([]byte, n)
	if _, e := io.ReadFull(c, raw); e != nil {
		return
	}
	var prev byte = 171
	for i, k := range raw {
		raw[i] = k ^ prev
		prev = k
	}
	req := string(raw)
	var response map[string]any
	f := d.Fault.Load()
	switch req {
	case `{"system":{"get_sysinfo":null}}`:
		sys := map[string]any{"model": "HS110(EU)", "mac": d.MACAddr, "feature": "TIM:ENE", "relay_state": 0, "err_code": 0}
		switch f {
		case 1:
			sys["feature"] = "TIM"
		case 2:
			sys["model"] = "HS300(US)"
		case 3:
			sys["mac"] = "00:00:00:00:00:00"
		case 4:
			delete(sys, "err_code")
		case 5:
			sys["child_num"] = 1
		}
		response = map[string]any{"system": map[string]any{"get_sysinfo": sys}}
	case `{"emeter":{"get_realtime":null}}`:
		m := map[string]any{"power": 0, "current": 0.218, "voltage": 230.5, "total": 1.234, "err_code": 0}
		if d.Milli {
			m = map[string]any{"power_mw": -32000, "current_ma": 218, "voltage_mv": 230500, "total_wh": 1234, "err_code": 0}
		}
		switch f {
		case 6:
			m["err_code"] = -1
		case 7:
			m["power_mw"] = nil
		case 8:
			m["power_mw"] = 0
			m["power"] = 9
		case 9:
			delete(m, "err_code")
		case 10:
			m["total_wh"] = -100
		}
		response = map[string]any{"emeter": map[string]any{"get_realtime": m}}
	default:
		d.Writes.Add(1)
		return
	}
	if f == 11 {
		binary.BigEndian.PutUint32(h[:], 65537)
		_, _ = c.Write(h[:])
		return
	}
	b, _ := json.Marshal(response)
	prev = 171
	for i, v := range b {
		b[i] = v ^ prev
		prev = b[i]
	}
	binary.BigEndian.PutUint32(h[:], uint32(len(b)))
	if f == 12 {
		_, _ = c.Write(h[:])
		_, _ = c.Write(b[:1])
		return
	}
	// Fragment header and body; connector must use io.ReadFull, not one Read.
	_, _ = c.Write(h[:2])
	_, _ = c.Write(h[2:])
	for i := 0; i < len(b); i += 3 {
		end := i + 3
		if end > len(b) {
			end = len(b)
		}
		_, _ = c.Write(b[i:end])
	}
}
