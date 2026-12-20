// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package remote opens SFTP sessions to saved hosts with Go's ssh client.
package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
)

// Target is everything needed to connect.
type Target struct {
	Name     string
	Address  string
	Port     int
	User     string
	KeyPath  string
	Password string
}

// TargetFor resolves a saved host with its profile. It fails with
// config.ErrLocked when the host's saved password is still locked.
func TargetFor(cfg *config.Config, h config.Host) (Target, error) {
	e := sshx.Resolve(cfg, h)
	pw, err := cfg.HostPassword(h)
	if err != nil {
		return Target{}, err
	}
	t := Target{Name: h.Name, Address: h.Address, Port: e.Port, User: e.User, KeyPath: e.KeyPath, Password: pw}
	if t.User == "" {
		if u, err := user.Current(); err == nil {
			t.User = u.Username
		}
	}
	return t, nil
}

func (t Target) hostPort() string { return net.JoinHostPort(t.Address, strconv.Itoa(t.Port)) }

// HostKeyError means the server's key is not in known_hosts (or does not match).
type HostKeyError struct {
	HostPort    string
	Key         ssh.PublicKey
	Fingerprint string
	Mismatch    bool
}

func (e *HostKeyError) Error() string {
	if e.Mismatch {
		return fmt.Sprintf("HOST KEY MISMATCH for %s (%s). Someone could be intercepting the connection, or the host was reinstalled; fix ~/.ssh/known_hosts yourself if you trust it.", e.HostPort, e.Fingerprint)
	}
	return fmt.Sprintf("unknown host key for %s (%s)", e.HostPort, e.Fingerprint)
}

// AuthError means every authentication method was rejected.
type AuthError struct{ Err error }

func (e *AuthError) Error() string { return "authentication failed: " + e.Err.Error() }

// Session is an open SFTP connection.
type Session struct {
	SSH  *ssh.Client
	SFTP *sftp.Client
}

// Close closes both clients.
func (s *Session) Close() {
	if s.SFTP != nil {
		s.SFTP.Close()
	}
	if s.SSH != nil {
		s.SSH.Close()
	}
}

func knownHostsPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".ssh", "known_hosts")
}

// TrustHostKey appends the key to ~/.ssh/known_hosts.
func TrustHostKey(e *HostKeyError) error {
	p := knownHostsPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintln(f, knownhosts.Line([]string{knownhosts.Normalize(e.HostPort)}, e.Key))
	return err
}

// knownAlgorithms lists the host key algorithms known_hosts has for hostPort, so
// the server is asked for a key type we can actually verify. Without this, a
// server with several key types can offer one that is not on record, which
// looks exactly like a changed (possibly hijacked) host key.
func knownAlgorithms(check ssh.HostKeyCallback, hostPort string) []string {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil
	}
	probe, err := ssh.NewPublicKey(pub) // a fresh key never matches...
	if err != nil {
		return nil
	}
	var ke *knownhosts.KeyError // ...so the error lists the keys on record
	if !errors.As(check(hostPort, &net.TCPAddr{IP: net.IPv4zero}, probe), &ke) {
		return nil
	}
	var algos []string
	seen := map[string]bool{}
	add := func(a ...string) {
		for _, x := range a {
			if !seen[x] {
				seen[x] = true
				algos = append(algos, x)
			}
		}
	}
	for _, k := range ke.Want {
		switch t := k.Key.Type(); t {
		case ssh.KeyAlgoRSA:
			add(ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA)
		default:
			add(t)
		}
	}
	return algos
}

// hostKeyCallback returns the callback used for connecting and the raw
// known_hosts checker (whose errors still carry the keys on record).
func hostKeyCallback() (ssh.HostKeyCallback, ssh.HostKeyCallback, error) {
	p := knownHostsPath()
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			return nil, nil, err
		}
	}
	check, err := knownhosts.New(p)
	if err != nil {
		return nil, nil, err
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := check(hostname, remote, key)
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) {
			return &HostKeyError{
				HostPort:    hostname,
				Key:         key,
				Fingerprint: ssh.FingerprintSHA256(key),
				Mismatch:    len(ke.Want) > 0,
			}
		}
		return err
	}, check, nil
}

func authMethods(t Target) ([]ssh.AuthMethod, error) {
	var signers []ssh.Signer
	var keyErr error

	keys := []string{t.KeyPath}
	if t.KeyPath == "" {
		home, _ := os.UserHomeDir()
		keys = []string{
			filepath.Join(home, ".ssh", "id_ed25519"),
			filepath.Join(home, ".ssh", "id_ecdsa"),
			filepath.Join(home, ".ssh", "id_rsa"),
		}
	}
	for _, k := range keys {
		data, err := os.ReadFile(config.ExpandHome(k))
		if err != nil {
			if t.KeyPath != "" {
				keyErr = err
			}
			continue
		}
		s, err := ssh.ParsePrivateKey(data)
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) && t.Password != "" {
			s, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(t.Password))
		}
		if err != nil {
			if t.KeyPath != "" {
				keyErr = fmt.Errorf("key %s: %w", k, err)
			}
			continue
		}
		signers = append(signers, s)
	}

	var methods []ssh.AuthMethod
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" && t.KeyPath == "" {
		if conn, err := net.Dial("unix", sock); err == nil {
			if agentSigners, err := agent.NewClient(conn).Signers(); err == nil {
				signers = append(signers, agentSigners...)
			}
		}
	}
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
	if t.Password != "" {
		pw := t.Password
		methods = append(methods,
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					if !echos[i] {
						answers[i] = pw
					}
				}
				return answers, nil
			}))
	}
	if len(methods) == 0 {
		if keyErr != nil {
			return nil, keyErr
		}
		return nil, &AuthError{Err: errors.New("no key, agent or password available")}
	}
	return methods, nil
}

// Dial connects and starts an SFTP session.
func Dial(t Target) (*Session, error) {
	hkc, raw, err := hostKeyCallback()
	if err != nil {
		return nil, fmt.Errorf("known_hosts: %w", err)
	}
	methods, err := authMethods(t)
	if err != nil {
		return nil, err
	}
	client, err := ssh.Dial("tcp", t.hostPort(), &ssh.ClientConfig{
		User:              t.User,
		Auth:              methods,
		HostKeyCallback:   hkc,
		HostKeyAlgorithms: knownAlgorithms(raw, t.hostPort()),
		Timeout:           15 * time.Second,
	})
	if err != nil {
		var hk *HostKeyError
		if errors.As(err, &hk) {
			return nil, hk
		}
		if isAuthErr(err) {
			return nil, &AuthError{Err: err}
		}
		return nil, err
	}
	sc, err := sftp.NewClient(client, sftp.UseConcurrentWrites(true), sftp.UseConcurrentReads(true))
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("start sftp: %w", err)
	}
	return &Session{SSH: client, SFTP: sc}, nil
}

func isAuthErr(err error) bool {
	s := err.Error()
	return strings.Contains(s, "unable to authenticate") || strings.Contains(s, "no supported methods remain")
}
