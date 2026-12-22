// Package ports inspects local sockets and compares them with configured
// endpoints. It never connects to a port and never signals its owner.
package ports

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"stackpilot/internal/procfs"
)

// Socket is a listening TCP socket or a bound UDP socket without a peer.
type Socket struct {
	Transport string // tcp or udp
	Family    string // ipv4 or ipv6
	Address   netip.Addr
	Port      int
	Inode     uint64
	User      int
}

const (
	stateListen = "0A" // TCP_LISTEN
	stateClose  = "07" // the state of a UDP socket without a connected peer
)

// address decodes the kernel's hexadecimal form. Each 32-bit word is stored
// in host byte order.
func address(text string) (netip.Addr, bool) {
	b, err := hex.DecodeString(text)
	if err != nil || len(b) != 4 && len(b) != 16 {
		return netip.Addr{}, false
	}
	for i := 0; i < len(b); i += 4 {
		binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(b[i:]))
	}
	a, ok := netip.AddrFromSlice(b)
	return a, ok
}

func parse(b []byte, transport, family string) []Socket {
	want := stateListen
	if transport == "udp" {
		want = stateClose
	}
	var list []Socket
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		// Connected sockets have other states. They are not listeners.
		if len(f) < 10 || f[3] != want {
			continue
		}
		host, port, ok := strings.Cut(f[1], ":")
		n, err := strconv.ParseUint(port, 16, 16)
		a, valid := address(host)
		if !ok || err != nil || !valid || n == 0 {
			continue
		}
		user, _ := strconv.Atoi(f[7])
		inode, _ := strconv.ParseUint(f[9], 10, 64)
		list = append(list, Socket{transport, family, a, int(n), inode, user})
	}
	return list
}

// Sockets reads the network namespace of StackPilot. Other namespaces, such as
// those of containers, are not visible here.
func Sockets(proc procfs.FS) ([]Socket, error) {
	var list []Socket
	found := false
	for _, source := range []struct{ file, transport, family string }{{"tcp", "tcp", "ipv4"}, {"tcp6", "tcp", "ipv6"}, {"udp", "udp", "ipv4"}, {"udp6", "udp", "ipv6"}} {
		b, err := proc.Read("net/" + source.file)
		if errors.Is(err, fs.ErrNotExist) {
			continue // IPv6 can be disabled
		}
		if err != nil {
			return nil, err
		}
		found = true
		list = append(list, parse(b, source.transport, source.family)...)
	}
	if !found {
		return nil, errors.New("Linux socket tables are not available")
	}
	return list, nil
}

// overlap compares two bound addresses on the same port and transport.
// Certain is false when the result depends on socket options, which these
// tables do not show: an IPv6 wildcard may or may not include IPv4.
func overlap(a, b netip.Addr) (overlaps, certain bool) {
	a, b = a.Unmap().WithZone(""), b.Unmap().WithZone("")
	switch {
	case a == b:
		return true, true
	case a.Is4() == b.Is4():
		return a.IsUnspecified() || b.IsUnspecified(), true
	case a.Is6() && a.IsUnspecified(), b.Is6() && b.IsUnspecified():
		return true, false
	}
	return false, true
}

// hosts turns a configured host into bindable addresses. A name other than
// localhost is not resolved, so it returns nothing.
func hosts(host string) []netip.Addr {
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()}
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a.Unmap()}
	}
	return nil
}

// match reports whether an endpoint and a socket address the same binding.
func match(host []netip.Addr, socket netip.Addr) (overlaps, certain bool) {
	if len(host) == 0 {
		return true, false
	}
	for _, a := range host {
		if ok, sure := overlap(a, socket); ok {
			overlaps, certain = true, certain || sure
		}
	}
	return overlaps, certain
}

func transport(protocol string) string {
	if protocol == "udp" {
		return "udp"
	}
	return "tcp"
}

// onHost reports whether an address belongs to this computer.
func onHost(host []netip.Addr, local []netip.Addr) bool {
	if len(host) == 0 {
		return true // an unresolved name
	}
	return slices.ContainsFunc(host, func(a netip.Addr) bool {
		return a.IsLoopback() || a.IsUnspecified() || slices.Contains(local, a.WithZone(""))
	})
}
