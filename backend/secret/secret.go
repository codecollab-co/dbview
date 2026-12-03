// Package secret holds the password stores: the operating system keychain for
// real use and an in-memory store for tests and headless fallbacks.
package secret

import (
	"errors"
	"sync"

	"github.com/zalando/go-keyring"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Keychain stores secrets in the operating system keychain (macOS Keychain,
// Windows Credential Manager, Secret Service on Linux).
type Keychain struct {
	service string
}

// NewKeychain returns a store whose entries are grouped under service.
func NewKeychain(service string) *Keychain { return &Keychain{service: service} }

// Get returns the secret stored under ref, or NOT_FOUND.
func (k *Keychain) Get(ref string) (domain.Secret, error) {
	v, err := keyring.Get(k.service, ref)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errs.New(errs.NotFound, "No secret is stored under that reference.")
	}
	if err != nil {
		return "", err
	}
	return domain.Secret(v), nil
}

// Set stores or replaces the secret under ref.
func (k *Keychain) Set(ref string, value domain.Secret) error {
	return keyring.Set(k.service, ref, value.Reveal())
}

// Delete removes the secret under ref; a missing entry is not an error.
func (k *Keychain) Delete(ref string) error {
	err := keyring.Delete(k.service, ref)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// Memory is an in-memory store. Nothing survives the process.
type Memory struct {
	mu sync.Mutex
	m  map[string]domain.Secret
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{m: make(map[string]domain.Secret)} }

// Get returns the secret stored under ref, or NOT_FOUND.
func (s *Memory) Get(ref string) (domain.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[ref]
	if !ok {
		return "", errs.New(errs.NotFound, "No secret is stored under that reference.")
	}
	return v, nil
}

// Set stores or replaces the secret under ref.
func (s *Memory) Set(ref string, value domain.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[ref] = value
	return nil
}

// Delete removes the secret under ref; a missing entry is not an error.
func (s *Memory) Delete(ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, ref)
	return nil
}

// Len returns the number of stored secrets (for tests).
func (s *Memory) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}
