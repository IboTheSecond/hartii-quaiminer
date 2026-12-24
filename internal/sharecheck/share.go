// Package sharecheck binds worker input to a previously issued job.
// Consensus verification and final serialisation belong to the upstream client.
package sharecheck

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"math/big"
	"sync"
	"time"
)

type Lane string

const (
	SHABCH Lane = "sha-bch"
	SHABTC Lane = "sha-btc"
	Scrypt Lane = "scrypt"
	KawPoW Lane = "kawpow"
)

type Decision uint8

const (
	Invalid Decision = iota
	Eligible
	Withheld
)

type Job struct {
	ID, Session      string
	Lane             Lane
	Extra1           [4]byte
	Prefix, Suffix   string
	Difficulty       float64
	MinTime, MaxTime uint32
	Expires          time.Time
}
type Submission struct{ ID, Session, Extra2, NTime, Nonce string }
type Notification struct {
	Difficulty           float64
	Coinbase1, Coinbase2 string
	Extra2Size           int
}
type Donor struct {
	Coinbase    []byte
	Time, Nonce uint32
}

var ErrDuplicate = errors.New("proof already admitted")
var ErrCapacity = errors.New("unexpired proof capacity reached")
var ErrInvalid = errors.New("invalid or expired job or submission")

type Proofs struct {
	mu    sync.Mutex
	limit int
	used  map[[32]byte]time.Time
}

func NewProofs(limit int) *Proofs { return &Proofs{limit: limit, used: make(map[[32]byte]time.Time)} }

// Classify handles post-transition work only. Never infer a KawPoW share
// from a donor comparison. Use the chain classifier directly for KawPoW.
func Classify(l Lane, hash, target *big.Int, block bool) Decision {
	if l == KawPoW && block {
		return Withheld
	}
	if !donor(l) || hash == nil || target == nil || hash.Sign() < 0 || hash.BitLen() > 256 || target.Sign() <= 0 || target.Cmp(new(big.Int).Lsh(big.NewInt(1), 256)) > 0 {
		return Invalid
	}
	if hash.Cmp(target) < 0 {
		return Eligible
	}
	return Invalid
}
func donor(l Lane) bool { return l == SHABCH || l == SHABTC || l == Scrypt }

// Prefix and Suffix are the raw coinbase fragments from the verified
// template, in hex. The wire suffix includes four additional padding bytes.
func (j Job) Notices() (Notification, error) {
	if !donor(j.Lane) || j.ID == "" || j.Session == "" || j.MinTime > j.MaxTime || j.Expires.IsZero() || j.Difficulty <= 0 || math.IsNaN(j.Difficulty) || math.IsInf(j.Difficulty, 0) {
		return Notification{}, ErrInvalid
	}
	for _, fragment := range []string{j.Prefix, j.Suffix} {
		if len(fragment) > 2<<20 || len(fragment) == 0 {
			return Notification{}, ErrInvalid
		}
		if _, err := hex.DecodeString(fragment); err != nil {
			return Notification{}, ErrInvalid
		}
	}
	return Notification{Difficulty: j.Difficulty, Coinbase1: j.Prefix, Coinbase2: "00000000" + j.Suffix, Extra2Size: 4}, nil
}
func (j Job) Rebuild(s Submission, now time.Time) (Donor, error) {
	if j.ID != s.ID || j.Session != s.Session || now.IsZero() || !now.Before(j.Expires) {
		return Donor{}, ErrInvalid
	}
	n, err := j.Notices()
	if err != nil {
		return Donor{}, err
	}
	var fields [3][4]byte
	for i, v := range []string{s.Extra2, s.NTime, s.Nonce} {
		if len(v) != 8 {
			return Donor{}, ErrInvalid
		}
		if _, err = hex.Decode(fields[i][:], []byte(v)); err != nil {
			return Donor{}, ErrInvalid
		}
	}
	stamp := binary.BigEndian.Uint32(fields[1][:])
	if stamp < j.MinTime || stamp > j.MaxTime {
		return Donor{}, ErrInvalid
	}
	raw, err := hex.DecodeString(n.Coinbase1 + hex.EncodeToString(j.Extra1[:]) + s.Extra2 + n.Coinbase2)
	if err != nil {
		return Donor{}, ErrInvalid
	}
	return Donor{Coinbase: raw, Time: stamp, Nonce: binary.BigEndian.Uint32(fields[2][:])}, nil
}

// Admit reserves a verified upstream proof identity for one publication
// attempt. Ambiguous failures keep the reservation until the job expires.
func (p *Proofs) Admit(id [32]byte, now, expiry time.Time) error {
	if p == nil || p.limit < 1 || now.IsZero() || !now.Before(expiry) {
		return ErrInvalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.Before(p.used[id]) {
		return ErrDuplicate
	}
	if len(p.used) >= p.limit {
		for k, until := range p.used {
			if !now.Before(until) {
				delete(p.used, k)
			}
		}
		if len(p.used) >= p.limit {
			return ErrCapacity
		}
	}
	p.used[id] = expiry
	return nil
}
