package client

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/mirusu400/aram-networkd/protocol"
)

// ParseTCPRoutes reads a comma-separated list of guest:port=replacement:port mappings.
func ParseTCPRoutes(spec string) (map[string]string, error) {
	config := strings.TrimSpace(spec)
	if config == "" {
		return nil, nil
	}
	routes := make(map[string]string)
	for _, pair := range strings.Split(config, ",") {
		guest, server, found := strings.Cut(pair, "=")
		source, okSource := networkEndpoint(guest)
		target, okTarget := networkEndpoint(server)
		if !found || !okSource || !okTarget {
			return nil, fmt.Errorf("invalid ARAM_NETWORK_ROUTES entry %q: expected guest:port=server:port", pair)
		}
		if _, exists := routes[source]; exists {
			return nil, fmt.Errorf("duplicate ARAM_NETWORK_ROUTES destination %q", source)
		}
		routes[source] = target
	}
	return routes, nil
}

func networkEndpoint(s string) (string, bool) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(s))
	number, numberErr := strconv.ParseUint(port, 10, 16)
	if err != nil || numberErr != nil || number == 0 || host == "" || strings.ContainsAny(host, " \t\r\n=/*") {
		return "", false
	}
	return net.JoinHostPort(strings.ToLower(host), strconv.FormatUint(number, 10)), true
}

// TCPTransport maintains one active guest connection. The caller serializes
// Advance, SetRoutes, Active, and Close with machine execution.
type TCPTransport struct {
	routes map[string]string
	peer   *networkPeer
}

type networkPeer struct {
	id       uint64
	ctx      context.Context
	cancel   context.CancelFunc
	dialed   chan net.Conn
	conn     net.Conn
	incoming chan []byte
	written  chan bool
}

func (n *TCPTransport) Close() {
	if p := n.peer; p != nil {
		p.cancel()
		if p.conn != nil {
			_ = p.conn.Close()
		}
		n.peer = nil
	}
}

func (n *TCPTransport) Advance(m protocol.NetworkTransportMachine) error {
	if requests := m.NetworkRequests(); len(requests) != 0 {
		request := requests[0]
		if err := request.Validate(); err != nil {
			return err
		}
		switch request.Kind {
		case protocol.NetworkRequestDisconnect:
			if n.peer != nil && n.peer.id == request.Connection {
				n.Close()
			}
			return m.CompleteNetworkRequest(request.Sequence, true)
		case protocol.NetworkRequestConnect:
			return n.connect(m, request)
		case protocol.NetworkRequestWrite:
			p := n.peer
			if p == nil || p.id != request.Connection || p.conn == nil {
				return m.CompleteNetworkRequest(request.Sequence, false)
			}
			if p.written == nil {
				p.written = writeNetworkData(p.conn, request.Data)
			}
			select {
			case success := <-p.written:
				p.written = nil
				if !success {
					n.Close()
				}
				return m.CompleteNetworkRequest(request.Sequence, success)
			default:
			}
		}
	}
	if p := n.peer; p != nil && p.conn != nil {
		select {
		case data, open := <-p.incoming:
			if !open {
				n.Close()
				return m.DisconnectNetwork(p.id)
			}
			return m.ReceiveNetworkData(p.id, data)
		default:
		}
	}
	return nil
}

func (n *TCPTransport) connect(m protocol.NetworkTransportMachine, request protocol.NetworkRequest) error {
	source := net.JoinHostPort(strings.ToLower(request.Host), strconv.Itoa(int(request.Port)))
	target, ok := n.routes[source]
	if !ok {
		return m.CompleteNetworkRequest(request.Sequence, false)
	}
	if n.peer == nil || n.peer.id != request.Connection {
		n.Close()
		ctx, cancel := context.WithCancel(context.Background())
		p := &networkPeer{id: request.Connection, ctx: ctx, cancel: cancel, dialed: make(chan net.Conn)}
		n.peer = p
		go func() {
			dialer := net.Dialer{Timeout: 10 * time.Second}
			conn, _ := dialer.DialContext(ctx, "tcp", target)
			select {
			case p.dialed <- conn: // The frame thread now owns conn.
			case <-ctx.Done():
				if conn != nil {
					_ = conn.Close()
				}
			}
		}()
	}
	p := n.peer
	select {
	case conn := <-p.dialed:
		if conn == nil {
			n.Close()
			return m.CompleteNetworkRequest(request.Sequence, false)
		}
		p.conn = conn
		p.incoming = readNetworkData(p.ctx, conn, int(request.MaxReceiveBytes))
		return m.CompleteNetworkRequest(request.Sequence, true)
	default:
		return nil
	}
}

func writeNetworkData(conn net.Conn, data []byte) chan bool {
	done := make(chan bool, 1)
	go func() {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		count, err := conn.Write(data)
		done <- err == nil && count == len(data)
	}()
	return done
}

func readNetworkData(ctx context.Context, conn net.Conn, maxBytes int) chan []byte {
	packets := make(chan []byte, 1)
	go func() {
		defer close(packets)
		for {
			packet := make([]byte, min(maxBytes, 32<<10))
			n, err := conn.Read(packet)
			if n > 0 {
				select {
				case packets <- packet[:n]:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return packets
}

func (n *TCPTransport) SetRoutes(routes map[string]string) {
	n.Close()
	n.routes = routes
}

func (n *TCPTransport) Active() bool { return n.peer != nil }
