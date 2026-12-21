// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package tunnel

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
	"github.com/Loved-Ubuntu/Warp/internal/testsshd"
)

// ssh runs this test binary as its askpass helper.
func TestMain(m *testing.M) {
	if os.Getenv(sshx.AskpassEnv) == "1" {
		os.Exit(sshx.Askpass(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// TestLocalForward starts a real `ssh -L` through the test server with a stored password.
func TestLocalForward(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	srv := testsshd.Start(t, "alice", "s3cret", t.TempDir())
	kh := filepath.Join(t.TempDir(), "known_hosts")
	os.WriteFile(kh, []byte(srv.KnownHostsLine()+"\n"), 0o600)

	// an echo server as the tunnel's target
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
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

	cfg := &config.Config{}
	if err := cfg.CreateVault("master-pass"); err != nil {
		t.Fatal(err)
	}
	secret, err := cfg.Encrypt("s3cret")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Hosts = []config.Host{{
		ID: "h1", Name: "test", Address: srv.Host, Port: srv.Port, User: "alice", Secret: secret,
		ExtraArgs: "-o UserKnownHostsFile=" + kh + " -o StrictHostKeyChecking=yes -o PubkeyAuthentication=no",
	}}
	listen := freePort(t)
	tn := config.Tunnel{ID: "t1", Name: "echo", HostID: "h1", Type: config.TunnelLocal,
		BindAddr: "127.0.0.1", ListenPort: listen, TargetHost: "127.0.0.1", TargetPort: echo.Addr().(*net.TCPAddr).Port}

	if err := Start(cfg, tn); err != nil {
		t.Fatalf("start: %v\nlog: %s", err, LastLogLine("t1"))
	}
	defer Stop("t1")
	if _, ok := Running("t1"); !ok {
		t.Fatal("tunnel not reported as running")
	}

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

	if err := Stop("t1"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := Running("t1"); !ok {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("tunnel still running after Stop")
}

// TestStartFailureReportsReason checks that a tunnel which cannot come up says why.
func TestStartFailureReportsReason(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := &config.Config{Hosts: []config.Host{{ID: "h1", Name: "dead", Address: "127.0.0.1", Port: freePort(t)}}}
	tn := config.Tunnel{ID: "t2", Name: "x", HostID: "h1", Type: config.TunnelLocal, ListenPort: freePort(t), TargetPort: 80}
	err := Start(cfg, tn)
	if err == nil {
		Stop("t2")
		t.Fatal("expected an error")
	}
	if _, ok := Running("t2"); ok {
		t.Fatal("failed tunnel reported as running")
	}
	t.Logf("reason: %v", err)
}

// TestUnreachableServerIsNotReportedUp: a server that never answers must give
// an error, not a "running" tunnel with nothing behind it.
func TestUnreachableServerIsNotReportedUp(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	silent, err := net.Listen("tcp", "127.0.0.1:0") // accepts, never speaks SSH
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	cfg := &config.Config{Hosts: []config.Host{{ID: "h1", Name: "silent", Address: "127.0.0.1",
		Port: silent.Addr().(*net.TCPAddr).Port, ExtraArgs: "-o ConnectTimeout=2"}}}
	listen := freePort(t)
	tn := config.Tunnel{ID: "t3", Name: "x", HostID: "h1", Type: config.TunnelLocal, BindAddr: "127.0.0.1", ListenPort: listen, TargetPort: 80}

	start := time.Now()
	err = Start(cfg, tn)
	if err == nil {
		Stop("t3")
		t.Fatal("tunnel to a silent server reported as started")
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("took %s to give up", took)
	}
	if _, ok := Running("t3"); ok {
		t.Fatal("reported as running")
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", listen), time.Second); err == nil {
		c.Close()
		t.Fatal("local port is open although the tunnel failed")
	}
	t.Logf("reason after %s: %v", time.Since(start).Round(100*time.Millisecond), err)
}
