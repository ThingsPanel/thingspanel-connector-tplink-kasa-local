// Local synthetic server only. Bind loopback; CI can explicitly bind isolated lab interface.
package main

import (
	"github.com/ThingsPanel/thingspanel-connector-tplink-kasa-local/internal/fixture"
	"log"
	"os"
)

func main() {
	addr := os.Getenv("MOCK_LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9999"
	}
	mac := os.Getenv("MOCK_MAC")
	if mac == "" {
		mac = fixture.MAC
	}
	d, e := fixture.StartWithMAC(addr, os.Getenv("MOCK_MILLI") == "1", mac)
	if e != nil {
		log.Fatal(e)
	}
	defer d.Close()
	select {}
}
