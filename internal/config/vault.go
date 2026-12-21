// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

// Saved passwords are never written in plain text. They are encrypted with
// XChaCha20-Poly1305 under a key derived from the user's master password
// with Argon2id. Only the salt, the KDF parameters and an encrypted check
// value are stored, so the master password itself is not recoverable.

var (
	// ErrLocked means a saved password is needed but the master password has not been entered.
	ErrLocked = errors.New("saved passwords are locked: enter the master password")
	// ErrWrongMaster means the master password did not decrypt the vault.
	ErrWrongMaster = errors.New("wrong master password")
)

const vaultCheck = "warp-vault-v1"

// Vault holds what is needed to derive and verify the encryption key.
type Vault struct {
	Salt      string `json:"salt"`
	Time      uint32 `json:"time"`
	MemoryKiB uint32 `json:"memory_kib"`
	Threads   uint8  `json:"threads"`
	Check     string `json:"check"`
}

func (v *Vault) derive(master string) ([]byte, error) {
	salt, err := base64.StdEncoding.DecodeString(v.Salt)
	if err != nil {
		return nil, fmt.Errorf("vault salt: %w", err)
	}
	return argon2.IDKey([]byte(master), salt, v.Time, v.MemoryKiB, v.Threads, chacha20poly1305.KeySize), nil
}

func seal(key []byte, plain string) (string, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := aead.Seal(nonce, nonce, []byte(plain), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

func open(key []byte, enc string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return "", err
	}
	if len(data) < aead.NonceSize() {
		return "", errors.New("encrypted value is too short")
	}
	plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// HasVault reports whether a master password has been set up.
func (c *Config) HasVault() bool { return c.Vault != nil }

// Unlocked reports whether the master password has been entered this session.
func (c *Config) Unlocked() bool { return c.key != nil }

// CreateVault sets up a new master password. It does not save the config.
func (c *Config) CreateVault(master string) error {
	if c.Vault != nil {
		return errors.New("a master password already exists")
	}
	if len(master) < 8 {
		return errors.New("use at least 8 characters for the master password")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	v := &Vault{Salt: base64.StdEncoding.EncodeToString(salt), Time: 3, MemoryKiB: 64 * 1024, Threads: 4}
	key, err := v.derive(master)
	if err != nil {
		return err
	}
	if v.Check, err = seal(key, vaultCheck); err != nil {
		return err
	}
	c.Vault, c.key = v, key
	return nil
}

// Unlock checks the master password and keeps the key in memory.
func (c *Config) Unlock(master string) error {
	if c.Vault == nil {
		return errors.New("no master password has been set up")
	}
	key, err := c.Vault.derive(master)
	if err != nil {
		return err
	}
	if got, err := open(key, c.Vault.Check); err != nil || got != vaultCheck {
		return ErrWrongMaster
	}
	c.key = key
	return nil
}

// ChangeMaster re-encrypts every saved password under a new master password.
// The vault must be unlocked. It does not save the config.
func (c *Config) ChangeMaster(newMaster string) error {
	if !c.Unlocked() {
		return ErrLocked
	}
	type ref struct {
		dst   *string
		plain string
	}
	var refs []ref
	for i := range c.Hosts {
		if s := c.Hosts[i].Secret; s != "" {
			p, err := c.Decrypt(s)
			if err != nil {
				return err
			}
			refs = append(refs, ref{&c.Hosts[i].Secret, p})
		}
	}
	for i := range c.Profiles {
		if s := c.Profiles[i].Secret; s != "" {
			p, err := c.Decrypt(s)
			if err != nil {
				return err
			}
			refs = append(refs, ref{&c.Profiles[i].Secret, p})
		}
	}
	oldVault, oldKey := c.Vault, c.key
	c.Vault, c.key = nil, nil
	if err := c.CreateVault(newMaster); err != nil {
		c.Vault, c.key = oldVault, oldKey
		return err
	}
	for _, r := range refs {
		enc, err := c.Encrypt(r.plain)
		if err != nil {
			return err
		}
		*r.dst = enc
	}
	return nil
}

// Encrypt encrypts a password for storage. An empty password stays empty.
func (c *Config) Encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if !c.Unlocked() {
		return "", ErrLocked
	}
	return seal(c.key, plain)
}

// Decrypt decrypts a stored password.
func (c *Config) Decrypt(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	if !c.Unlocked() {
		return "", ErrLocked
	}
	p, err := open(c.key, enc)
	if err != nil {
		return "", fmt.Errorf("decrypt saved password: %w", err)
	}
	return p, nil
}

// HasPlaintext reports whether the config still holds passwords in plain text
// (written by an older version of warp).
func (c *Config) HasPlaintext() bool {
	for _, h := range c.Hosts {
		if h.LegacyPassword != "" {
			return true
		}
	}
	for _, p := range c.Profiles {
		if p.LegacyPassword != "" {
			return true
		}
	}
	return false
}

// EncryptPlaintext encrypts old plain-text passwords. The vault must be unlocked.
func (c *Config) EncryptPlaintext() error {
	for i := range c.Hosts {
		if pw := c.Hosts[i].LegacyPassword; pw != "" {
			enc, err := c.Encrypt(pw)
			if err != nil {
				return err
			}
			c.Hosts[i].Secret, c.Hosts[i].LegacyPassword = enc, ""
		}
	}
	for i := range c.Profiles {
		if pw := c.Profiles[i].LegacyPassword; pw != "" {
			enc, err := c.Encrypt(pw)
			if err != nil {
				return err
			}
			c.Profiles[i].Secret, c.Profiles[i].LegacyPassword = enc, ""
		}
	}
	return nil
}

// HostHasPassword reports whether connecting to h uses a saved password.
func (c *Config) HostHasPassword(h Host) bool {
	if h.Secret != "" || h.LegacyPassword != "" {
		return true
	}
	if p := c.Profile(h.ProfileID); p != nil {
		return p.Secret != "" || p.LegacyPassword != ""
	}
	return false
}

// NeedsUnlock reports whether connecting to h needs the master password first.
func (c *Config) NeedsUnlock(h Host) bool {
	if c.Unlocked() {
		return false
	}
	if h.Secret != "" {
		return true
	}
	if h.LegacyPassword != "" {
		return false
	}
	if p := c.Profile(h.ProfileID); p != nil {
		return p.Secret != ""
	}
	return false
}

// HostPassword returns the saved password for h (its own, else its profile's), decrypted.
func (c *Config) HostPassword(h Host) (string, error) {
	switch {
	case h.Secret != "":
		return c.Decrypt(h.Secret)
	case h.LegacyPassword != "":
		return h.LegacyPassword, nil
	}
	if p := c.Profile(h.ProfileID); p != nil {
		if p.Secret != "" {
			return c.Decrypt(p.Secret)
		}
		return p.LegacyPassword, nil
	}
	return "", nil
}

// ErrWrongPassword means a password did not open data sealed with SealWithPassword.
var ErrWrongPassword = errors.New("wrong password, or the file is damaged")

// Sealed is data encrypted with a password of its own (used for exports).
type Sealed struct {
	Salt      string `json:"salt"`
	Time      uint32 `json:"time"`
	MemoryKiB uint32 `json:"memory_kib"`
	Threads   uint8  `json:"threads"`
	Data      string `json:"data"`
}

// SealWithPassword encrypts plain with a key derived from password (Argon2id + XChaCha20-Poly1305).
func SealWithPassword(password string, plain []byte) (Sealed, error) {
	if len(password) < 8 {
		return Sealed{}, errors.New("use at least 8 characters for the password")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return Sealed{}, err
	}
	v := &Vault{Salt: base64.StdEncoding.EncodeToString(salt), Time: 3, MemoryKiB: 64 * 1024, Threads: 4}
	key, err := v.derive(password)
	if err != nil {
		return Sealed{}, err
	}
	data, err := seal(key, string(plain))
	if err != nil {
		return Sealed{}, err
	}
	return Sealed{Salt: v.Salt, Time: v.Time, MemoryKiB: v.MemoryKiB, Threads: v.Threads, Data: data}, nil
}

// OpenWithPassword decrypts data sealed with SealWithPassword.
func OpenWithPassword(s Sealed, password string) ([]byte, error) {
	// The parameters come from the file: refuse values that would make
	// opening a crafted file take minutes or gigabytes.
	if s.Time == 0 || s.Time > 10 || s.MemoryKiB == 0 || s.MemoryKiB > 1<<20 || s.Threads == 0 || s.Threads > 16 {
		return nil, errors.New("unsupported encryption parameters in the file")
	}
	v := &Vault{Salt: s.Salt, Time: s.Time, MemoryKiB: s.MemoryKiB, Threads: s.Threads}
	key, err := v.derive(password)
	if err != nil {
		return nil, err
	}
	plain, err := open(key, s.Data)
	if err != nil {
		return nil, ErrWrongPassword
	}
	return []byte(plain), nil
}

// HasSecrets reports whether any saved password is encrypted (exporting needs the master password).
func (c *Config) HasSecrets() bool {
	for _, h := range c.Hosts {
		if h.Secret != "" {
			return true
		}
	}
	for _, p := range c.Profiles {
		if p.Secret != "" {
			return true
		}
	}
	return false
}
