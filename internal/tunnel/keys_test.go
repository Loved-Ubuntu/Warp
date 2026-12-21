// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package tunnel

import (
	"bufio"
	"fmt"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/testsshd"
)

// echoServer answers one line with "echo: <line>".
func echoServer(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				line, _ := bufio.NewReader(c).ReadString('\n')
				fmt.Fprint(c, "echo: "+line)
				c.Close()
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// tunnelWithKey starts a real background tunnel that logs in with the given
// key only, sends a line through it and stops it.
func tunnelWithKey(t *testing.T, id string, pub ssh.PublicKey, keyPath, extra string) {
	t.Helper()
	testsshd.Need(t, "ssh")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	srv := testsshd.StartWithKeys(t, "alice", "unused-password", t.TempDir(), pub)
	cfg := &config.Config{Hosts: []config.Host{{ID: "h1", Name: "test", Address: srv.Host, Port: srv.Port,
		User: "alice", KeyPath: keyPath, ExtraArgs: srv.KeyOnlyArgs(t) + " " + extra}}}
	listen := freePort(t)
	tn := config.Tunnel{ID: id, Name: id, HostID: "h1", Type: config.TunnelLocal, BindAddr: "127.0.0.1",
		ListenPort: listen, TargetHost: "127.0.0.1", TargetPort: echoServer(t)}

	if err := Start(cfg, tn); err != nil {
		t.Fatalf("start: %v\nlog: %s", err, LastLogLine(id))
	}
	defer Stop(id)
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", listen), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(c, "ping\n")
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	reply, _ := bufio.NewReader(c).ReadString('\n')
	c.Close()
	if reply != "echo: ping\n" {
		t.Fatalf("reply through tunnel = %q", reply)
	}
}

// TestTunnelWithAgentKey: a PIV or OpenPGP YubiKey (key only in an agent).
func TestTunnelWithAgentKey(t *testing.T) {
	pubPath, pub := testsshd.AgentKey(t)
	tunnelWithKey(t, "agent-tunnel", pub, pubPath, "")
}

// TestTunnelWithSecurityKey: a FIDO2 YubiKey (id_ed25519_sk), faked by sk-dummy.
func TestTunnelWithSecurityKey(t *testing.T) {
	key, pub, opt := testsshd.SecurityKey(t)
	tunnelWithKey(t, "sk-tunnel", pub, key, opt)
}
