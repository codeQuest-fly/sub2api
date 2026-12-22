package service

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

var errSubnetPoolExhausted = errors.New("inject subnet pool exhausted")

type subnetState struct {
	Allocations map[string]string `json:"allocations"`
}

// subnetAllocator reserves one non-overlapping Docker subnet per inject
// deployment. It is deliberately file-backed: the Sub2API inject service
// already owns INJECT_DATA_DIR, and the file survives container restarts
// without a database migration. A process mutex plus flock keeps concurrent
// account creation serialized.
type subnetAllocator struct {
	mu        sync.Mutex
	base      netip.Prefix
	prefix    int
	statePath string
	lockPath  string
}

func newSubnetAllocator(dataDir string) (*subnetAllocator, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("INJECT_SUBNET_ENABLED"))) {
	case "0", "false", "no", "off":
		return nil, nil
	}
	baseText := strings.TrimSpace(os.Getenv("INJECT_SUBNET_BASE"))
	if baseText == "" {
		baseText = "10.250.0.0/16"
	}
	base, err := netip.ParsePrefix(baseText)
	if err != nil {
		return nil, fmt.Errorf("INJECT_SUBNET_BASE: %w", err)
	}
	base = base.Masked()
	if !base.Addr().Is4() {
		return nil, errors.New("INJECT_SUBNET_BASE must be IPv4")
	}
	prefix := 24
	if raw := strings.TrimSpace(os.Getenv("INJECT_SUBNET_PREFIX")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("INJECT_SUBNET_PREFIX: %w", err)
		}
		prefix = value
	}
	if prefix < base.Bits() || prefix > 30 {
		return nil, fmt.Errorf("INJECT_SUBNET_PREFIX must be between %d and 30", base.Bits())
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	allocator := &subnetAllocator{
		base:      base,
		prefix:    prefix,
		statePath: filepath.Join(dataDir, ".subnets.json"),
		lockPath:  filepath.Join(dataDir, ".subnets.lock"),
	}
	if err := allocator.ensure(); err != nil {
		return nil, err
	}
	return allocator, nil
}

func (a *subnetAllocator) ensure() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.withLock(func() error {
		state, err := a.readState()
		if err != nil {
			return err
		}
		if len(state.Allocations) == 0 {
			return a.writeState(state)
		}
		return nil
	})
}

func (a *subnetAllocator) Allocate(deploymentID string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var allocated string
	err := a.withLock(func() error {
		state, err := a.readState()
		if err != nil {
			return err
		}
		for subnet, owner := range state.Allocations {
			if owner == deploymentID {
				allocated = subnet
				return nil
			}
		}
		for index := 0; index < a.count(); index++ {
			candidate := a.subnetAt(index)
			if _, used := state.Allocations[candidate]; used {
				continue
			}
			state.Allocations[candidate] = deploymentID
			if err := a.writeState(state); err != nil {
				return err
			}
			allocated = candidate
			return nil
		}
		return errSubnetPoolExhausted
	})
	if err != nil {
		return "", err
	}
	return allocated, nil
}

func (a *subnetAllocator) Release(deploymentID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.withLock(func() error {
		state, err := a.readState()
		if err != nil {
			return err
		}
		changed := false
		for subnet, owner := range state.Allocations {
			if owner == deploymentID {
				delete(state.Allocations, subnet)
				changed = true
			}
		}
		if !changed {
			return nil
		}
		return a.writeState(state)
	})
}

func (a *subnetAllocator) count() int {
	return 1 << (a.prefix - a.base.Bits())
}

func (a *subnetAllocator) subnetAt(index int) string {
	base := a.base.Addr().As4()
	value := binary.BigEndian.Uint32(base[:]) + uint32(index)<<(32-a.prefix)
	var address [4]byte
	binary.BigEndian.PutUint32(address[:], value)
	return netip.PrefixFrom(netip.AddrFrom4(address), a.prefix).String()
}

func (a *subnetAllocator) withLock(fn func() error) error {
	lock, err := os.OpenFile(a.lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn()
}

func (a *subnetAllocator) readState() (subnetState, error) {
	state := subnetState{Allocations: map[string]string{}}
	raw, err := os.ReadFile(a.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if len(raw) == 0 {
		return state, nil
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return state, fmt.Errorf("inject subnet state: %w", err)
	}
	if state.Allocations == nil {
		state.Allocations = map[string]string{}
	}
	return state, nil
}

func (a *subnetAllocator) writeState(state subnetState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	directory := filepath.Dir(a.statePath)
	temp, err := os.CreateTemp(directory, ".subnets-*.tmp")
	if err != nil {
		return err
	}
	name := temp.Name()
	cleanup := func() { _ = os.Remove(name) }
	defer cleanup()
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, a.statePath); err != nil {
		return err
	}
	if handle, err := os.Open(directory); err == nil {
		_ = handle.Sync()
		_ = handle.Close()
	}
	return nil
}
