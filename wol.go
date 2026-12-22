package main

import (
	"encoding/hex"
	"errors"
	"net"
	"strings"
)

// parseMAC разбирает MAC в 6 байт (форматы: AA:BB:CC:DD:EE:FF, AA-BB-..., без разделителей).
func parseMAC(s string) ([6]byte, error) {
	var mac [6]byte
	clean := strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(strings.TrimSpace(s))
	if len(clean) != 12 {
		return mac, errors.New("некорректный MAC-адрес")
	}
	b, err := hex.DecodeString(clean)
	if err != nil || len(b) != 6 {
		return mac, errors.New("некорректный MAC-адрес")
	}
	copy(mac[:], b)
	return mac, nil
}

// sendWOL отправляет «волшебный пакет» Wake-on-LAN. Общий широковещательный адрес 255.255.255.255
// Windows отправляет только через одну сетевую карту, и если у сервера их несколько (VirtualBox, VPN, Wi-Fi),
// пакет может уйти не в ту сеть. Поэтому пакет идёт ещё и на широковещательный адрес каждой сети сервера.
func sendWOL(macStr string) error {
	mac, err := parseMAC(macStr)
	if err != nil {
		return err
	}
	packet := wolPacket(mac)
	var sent int
	var lastErr error
	for _, ip := range wolTargets() {
		for _, port := range []int{9, 7} {
			conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: port})
			if err != nil {
				lastErr = err
				continue
			}
			if _, err := conn.Write(packet); err == nil {
				sent++
			} else {
				lastErr = err
			}
			conn.Close()
		}
	}
	if sent == 0 && lastErr != nil {
		return lastErr
	}
	return nil
}

// wolPacket: 6 × 0xFF и 16 раз MAC.
func wolPacket(mac [6]byte) []byte {
	packet := make([]byte, 102)
	for i := 0; i < 6; i++ {
		packet[i] = 0xFF
	}
	for i := 0; i < 16; i++ {
		copy(packet[6+i*6:], mac[:])
	}
	return packet
}

// wolTargets — 255.255.255.255 и широковещательные адреса локальных сетей IPv4.
func wolTargets() []net.IP {
	out := []net.IP{net.IPv4bcast}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if b := directedBroadcast(n); b != nil {
					out = append(out, b)
				}
			}
		}
	}
	return out
}

// directedBroadcast: 192.168.1.20/24 → 192.168.1.255. Только частные сети, чтобы не слать пакеты наружу.
func directedBroadcast(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	if ip == nil || !ip.IsPrivate() || len(n.Mask) < 4 {
		return nil
	}
	mask := n.Mask[len(n.Mask)-4:]
	b := make(net.IP, 4)
	for i := range b {
		b[i] = ip[i] | ^mask[i]
	}
	return b
}
