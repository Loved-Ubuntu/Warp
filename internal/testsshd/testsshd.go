// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package testsshd is a tiny in-process SSH server for tests: password auth,
// the sftp subsystem and direct-tcpip forwarding (ssh -L / -D).
package testsshd

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Server is a running test server.
type Server struct {
	Host    string
	Port    int
	HostKey ssh.PublicKey
	ln      net.Listener
	wg      sync.WaitGroup
}

// KnownHostsLine is a known_hosts entry for this server.
func (s *Server) KnownHostsLine() string {
	return knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))}, s.HostKey)
}

// Start runs a server on 127.0.0.1 that accepts user/password and serves files from root.
func Start(t testing.TB, user, password, root string) *Server {
	return StartWithKeys(t, user, password, root)
}

// StartWithKeys is Start that also accepts public-key logins with any of keys
// (including security-key types such as sk-ssh-ed25519@openssh.com).
func StartWithKeys(t testing.TB, user, password, root string, keys ...ssh.PublicKey) *Server {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == user && string(pw) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			for _, k := range keys {
				if c.User() == user && bytes.Equal(k.Marshal(), key.Marshal()) {
					return nil, nil
				}
			}
			return nil, fmt.Errorf("unknown key")
		},
	}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, HostKey: signer.PublicKey(), ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c, cfg, root)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return s
}

func (s *Server) serve(c net.Conn, cfg *ssh.ServerConfig, root string) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		switch nc.ChannelType() {
		case "session":
			ch, creqs, err := nc.Accept()
			if err != nil {
				continue
			}
			go func() {
				for r := range creqs {
					if r.Type == "exec" { // "ssh host <command>": answer so tests see the login worked
						var p struct{ Command string }
						ssh.Unmarshal(r.Payload, &p)
						r.Reply(true, nil)
						fmt.Fprintf(ch, "ran: %s\n", p.Command)
						ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
						ch.Close()
						return
					}
					if r.Type == "subsystem" && len(r.Payload) >= 4 && string(r.Payload[4:]) == "sftp" {
						r.Reply(true, nil)
						srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
						if err == nil {
							_ = srv.Serve()
						}
						ch.Close()
						return
					}
					r.Reply(false, nil)
				}
			}()
		case "direct-tcpip":
			var p struct {
				Host     string
				Port     uint32
				OrigHost string
				OrigPort uint32
			}
			if err := ssh.Unmarshal(nc.ExtraData(), &p); err != nil {
				nc.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			target, err := net.Dial("tcp", net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))))
			if err != nil {
				nc.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			ch, creqs, err := nc.Accept()
			if err != nil {
				target.Close()
				continue
			}
			go ssh.DiscardRequests(creqs)
			go func() {
				go func() { io.Copy(ch, target); ch.CloseWrite() }()
				io.Copy(target, ch)
				target.Close()
			}()
		default:
			nc.Reject(ssh.UnknownChannelType, "not supported")
		}
	}
}
