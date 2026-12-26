// Package minercheck enforces fail-closed Cyprus-1 UnlockDesk v2 safety and checks
// that a payout address is a plain Quai-ledger wallet. It reads the chain only.
package minercheck

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/dominant-strategies/go-quai/internal/deskcheck"
	"github.com/dominant-strategies/go-quai/internal/desktransport"
	"golang.org/x/crypto/sha3"
)

const (
	DefaultRPC                = "https://rpc.quai.network/cyprus1"
	DefaultUnlockDesk         = "0x0073d63dF79E11AF570C08E83ac7F59d995582bF"
	DefaultUnlockDeskCodeHash = "0x67229faad011ba4ffe3830bc23bf44eb0faa3753c98b4340d52bb119e173e734"

	EpochBlocks            uint64 = 50_000
	Lock3Blocks            uint64 = 6_307_200
	PrecompileKickInHeight uint64 = 5 * 7 * 17_280 // 604,800 blocks (5 weeks)

	selSalesPaused = "0xb6b97664"
	selBidCount    = "0xb40a5627"
	selBid         = "0x454a2ab3"
	selTotalEscrow = "0xa3d89844"
)

// RPCReader abstracts desktransport.Client.Read for deterministic offline tests.
type RPCReader interface {
	Read(ctx context.Context, method string, params ...any) (json.RawMessage, error)
}

type Config struct {
	DeskAddress        string
	DeskCodeHash       string
	RequireCoveringBid bool
	BidScanBudget      time.Duration
	DeskTTL            time.Duration
	MinerTTL           time.Duration
	TransientGrace     time.Duration
}

func DefaultConfig() Config {
	return Config{
		DeskAddress:        DefaultUnlockDesk,
		DeskCodeHash:       DefaultUnlockDeskCodeHash,
		RequireCoveringBid: false,
		DeskTTL:            2 * time.Minute,
		MinerTTL:           3 * time.Minute,
		TransientGrace:     5 * time.Minute,
	}
}

type DeskSnapshot struct {
	CheckedAt          time.Time
	ChainID            uint64
	Head               uint64
	CurrentEpoch       uint32
	NextRoundedUnlock  uint64
	SalesPaused        bool
	BidCount           uint64
	CoveringLock3Bids  int
	BestDiscountBPS    uint16
	TotalEscrowWei     *big.Int
	CoveringEscrowWei  *big.Int
	CoverageWarning    string
}

// MinerSnapshot records a payout address that was verified as a plain wallet.
type MinerSnapshot struct {
	Miner     deskcheck.Address
	CheckedAt time.Time
}

type Verifier struct {
	rpc      RPCReader
	cfg      Config
	deskAddr deskcheck.Address
	deskHash deskcheck.Hash

	mu         sync.Mutex
	codeOKAt   time.Time
	deskSnap   *DeskSnapshot
	minerCache map[deskcheck.Address]MinerSnapshot
}

func NewVerifier(endpoint string, localDev bool, cfg Config) (*Verifier, error) {
	tr, err := desktransport.New(endpoint, localDev)
	if err != nil {
		return nil, err
	}
	return NewVerifierWithReader(tr, cfg)
}

func NewVerifierWithReader(r RPCReader, cfg Config) (*Verifier, error) {
	if r == nil {
		return nil, errors.New("nil RPC reader")
	}
	deskAddr, err := ParseCyprus1QuaiAddress(cfg.DeskAddress)
	if err != nil {
		return nil, fmt.Errorf("invalid UnlockDesk address: %w", err)
	}
	deskHash, err := parseHash32(cfg.DeskCodeHash)
	if err != nil {
		return nil, fmt.Errorf("invalid UnlockDesk codehash: %w", err)
	}
	if cfg.BidScanBudget <= 0 {
		cfg.BidScanBudget = 4 * time.Second
	}
	if cfg.DeskTTL <= 0 {
		cfg.DeskTTL = 2 * time.Minute
	}
	if cfg.MinerTTL <= 0 {
		cfg.MinerTTL = 3 * time.Minute
	}
	if cfg.TransientGrace < 0 {
		cfg.TransientGrace = 0
	}
	return &Verifier{
		rpc:        r,
		cfg:        cfg,
		deskAddr:   deskAddr,
		deskHash:   deskHash,
		minerCache: make(map[deskcheck.Address]MinerSnapshot),
	}, nil
}

// ChecksumAddress returns the EIP-55 mixed-case address required by Quai JSON-RPC.
func ChecksumAddress(a deskcheck.Address) string {
	lower := hex.EncodeToString(a[:])
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte(lower))
	sum := hex.EncodeToString(h.Sum(nil))
	var b strings.Builder
	b.Grow(42)
	b.WriteString("0x")
	for i := 0; i < 40; i++ {
		c := lower[i]
		if c >= 'a' && c <= 'f' && sum[i] >= '8' {
			c -= 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// ParseCyprus1QuaiAddress enforces 0x + 40 hex, valid mixed-case checksum (if mixed),
// Cyprus-1 shard prefix (byte 0 == 0x00), Quai ledger (byte 1 < 0x80), and non-placeholder.
func ParseCyprus1QuaiAddress(s string) (deskcheck.Address, error) {
	s = strings.TrimSpace(s)
	if len(s) != 42 || (!strings.HasPrefix(s, "0x") && !strings.HasPrefix(s, "0X")) {
		return deskcheck.Address{}, errors.New("address must be 0x followed by 40 hex digits")
	}
	raw, err := hex.DecodeString(s[2:])
	if err != nil || len(raw) != 20 {
		return deskcheck.Address{}, errors.New("address contains non-hex characters")
	}
	var out deskcheck.Address
	copy(out[:], raw)
	if IsPlaceholderAddress(out) {
		return deskcheck.Address{}, errors.New("zero or placeholder address is rejected")
	}
	if out[0] != 0x00 {
		return deskcheck.Address{}, errors.New("address is outside Cyprus-1 shard [0,0] (must start 0x00)")
	}
	if out[1]&0x80 != 0 {
		return deskcheck.Address{}, errors.New("Qi UTXO ledger address (0x008..0x00f) cannot receive EVM Lock-3 tranches")
	}
	body := s[2:]
	if body != strings.ToLower(body) && body != strings.ToUpper(body) && ChecksumAddress(out) != "0x"+body {
		return deskcheck.Address{}, errors.New("mixed-case EIP-55 checksum mismatch")
	}
	return out, nil
}

func IsPlaceholderAddress(a deskcheck.Address) bool {
	if a == (deskcheck.Address{}) {
		return true
	}
	allSame := true
	for i := 1; i < 20; i++ {
		if a[i] != a[0] {
			allSame = false
			break
		}
	}
	if allSame {
		return true
	}
	hexLower := hex.EncodeToString(a[:])
	return strings.HasSuffix(hexLower, "0000000000000000dead") ||
		strings.HasPrefix(hexLower, "000000000000000000000000000000000000")
}

func parseHash32(s string) (deskcheck.Hash, error) {
	s = strings.TrimSpace(s)
	if len(s) != 66 || !strings.HasPrefix(s, "0x") {
		return deskcheck.Hash{}, errors.New("hash must be 0x + 64 hex chars")
	}
	b, err := hex.DecodeString(s[2:])
	if err != nil || len(b) != 32 {
		return deskcheck.Hash{}, errors.New("invalid hex hash")
	}
	var h deskcheck.Hash
	copy(h[:], b)
	if h == (deskcheck.Hash{}) {
		return deskcheck.Hash{}, errors.New("zero hash not allowed")
	}
	return h, nil
}

func keccakCodeHash(codeHex string) (deskcheck.Hash, int, error) {
	if !strings.HasPrefix(codeHex, "0x") || len(codeHex) <= 2 || len(codeHex)%2 != 0 {
		return deskcheck.Hash{}, 0, errors.New("contract has empty or invalid runtime bytecode")
	}
	raw, err := hex.DecodeString(codeHex[2:])
	if err != nil || len(raw) == 0 {
		return deskcheck.Hash{}, 0, errors.New("invalid bytecode hex")
	}
	h := sha3.NewLegacyKeccak256()
	h.Write(raw)
	var out deskcheck.Hash
	copy(out[:], h.Sum(nil))
	return out, len(raw), nil
}

func (v *Verifier) readString(ctx context.Context, method string, params ...any) (string, error) {
	raw, err := v.rpc.Read(ctx, method, params...)
	if err != nil {
		return "", err
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("non-string JSON-RPC result")
	}
	return s, nil
}

func (v *Verifier) ethCall(ctx context.Context, to deskcheck.Address, data string) (string, error) {
	return v.readString(ctx, "quai_call", map[string]string{
		"to":   ChecksumAddress(to),
		"data": data,
	}, "latest")
}

func padAddressArg(a deskcheck.Address) string {
	return strings.Repeat("0", 24) + hex.EncodeToString(a[:])
}

func padUintArg(n uint64) string {
	return fmt.Sprintf("%064x", n)
}

func (v *Verifier) verifyImmutableCodes(ctx context.Context, now time.Time) error {
	v.mu.Lock()
	fresh := !v.codeOKAt.IsZero() && now.Sub(v.codeOKAt) < 10*time.Minute
	v.mu.Unlock()
	if fresh {
		return nil
	}

	chainHex, err := v.readString(ctx, "quai_chainId")
	if err != nil {
		return fmt.Errorf("read quai_chainId: %w", err)
	}
	chainID, err := deskcheck.DecodeQuantityUint64(chainHex)
	if err != nil {
		return fmt.Errorf("decode quai_chainId: %w", err)
	}
	if chainID != 9 {
		return refuse(fmt.Sprintf("unexpected chainId %d, require Cyprus-1 chainId 9", chainID))
	}

	deskCode, err := v.readString(ctx, "quai_getCode", ChecksumAddress(v.deskAddr), "latest")
	if err != nil {
		return fmt.Errorf("read UnlockDesk bytecode: %w", err)
	}
	gotDeskHash, _, err := keccakCodeHash(deskCode)
	if err != nil || gotDeskHash != v.deskHash {
		return refuse("UnlockDesk runtime codehash mismatch or missing contract, fail-closed to prevent coinbase burn")
	}

	v.mu.Lock()
	v.codeOKAt = now
	v.mu.Unlock()
	return nil
}

// errRefused marks an answer from the chain that must stop work at once (paused desk,
// wrong chain, changed code). Only a failed read may use the grace window.
var errRefused = errors.New("refused by on-chain state")

func refuse(message string) error { return fmt.Errorf("%s (%w)", message, errRefused) }

// CheckDesk verifies Cyprus-1 chainId, UnlockDesk v2 runtime codehash, precompile kick-in height,
// salesPaused() == false, and scans newest bids downward with rounded unlock height.
func (v *Verifier) CheckDesk(ctx context.Context, now time.Time) (DeskSnapshot, error) {
	v.mu.Lock()
	cached := v.deskSnap
	v.mu.Unlock()
	if cached != nil && !now.Before(cached.CheckedAt) && now.Sub(cached.CheckedAt) < v.cfg.DeskTTL {
		return *cached, nil
	}

	snap, err := v.refreshDesk(ctx, now)
	if err != nil {
		if errors.Is(err, errRefused) {
			v.mu.Lock()
			v.deskSnap = nil
			v.mu.Unlock()
			return DeskSnapshot{}, err
		}
		// Bounded transient-RPC grace ONLY after an initial verified non-paused check.
		if cached != nil && !cached.SalesPaused && now.Sub(cached.CheckedAt) < v.cfg.DeskTTL+v.cfg.TransientGrace {
			return *cached, nil
		}
		return DeskSnapshot{}, err
	}

	v.mu.Lock()
	v.deskSnap = &snap
	v.mu.Unlock()
	return snap, nil
}

func (v *Verifier) refreshDesk(ctx context.Context, now time.Time) (DeskSnapshot, error) {
	if err := v.verifyImmutableCodes(ctx, now); err != nil {
		return DeskSnapshot{}, err
	}
	headHex, err := v.readString(ctx, "quai_blockNumber")
	if err != nil {
		return DeskSnapshot{}, fmt.Errorf("read quai_blockNumber: %w", err)
	}
	head, err := deskcheck.DecodeQuantityUint64(headHex)
	if err != nil || head < PrecompileKickInHeight {
		return DeskSnapshot{}, fmt.Errorf("Cyprus-1 height %d is below CoinbaseLockupPrecompileKickInHeight (%d)", head, PrecompileKickInHeight)
	}

	pausedHex, err := v.ethCall(ctx, v.deskAddr, selSalesPaused)
	if err != nil {
		return DeskSnapshot{}, fmt.Errorf("read UnlockDesk.salesPaused: %w", err)
	}
	paused, err := deskcheck.DecodeABIBool(pausedHex)
	if err != nil {
		return DeskSnapshot{}, err
	}
	if paused {
		return DeskSnapshot{}, refuse("UnlockDesk salesPaused() is true, halting Lock-3 job issuance")
	}

	bidCountHex, err := v.ethCall(ctx, v.deskAddr, selBidCount)
	if err != nil {
		return DeskSnapshot{}, fmt.Errorf("read UnlockDesk.bidCount: %w", err)
	}
	bidCount, err := deskcheck.DecodeABIUint64(bidCountHex)
	if err != nil {
		return DeskSnapshot{}, err
	}

	escrowHex, err := v.ethCall(ctx, v.deskAddr, selTotalEscrow)
	if err != nil {
		return DeskSnapshot{}, fmt.Errorf("read UnlockDesk.totalEscrow: %w", err)
	}
	if len(escrowHex) != 66 || !strings.HasPrefix(escrowHex, "0x") {
		return DeskSnapshot{}, errors.New("invalid totalEscrow ABI word")
	}
	escrowBytes, err := hex.DecodeString(escrowHex[2:])
	if err != nil {
		return DeskSnapshot{}, err
	}
	totalEscrow := new(big.Int).SetBytes(escrowBytes)

	unlockEst, err := deskcheck.EstimateUnlock(head+1, head+1, EpochBlocks, Lock3Blocks)
	if err != nil {
		return DeskSnapshot{}, err
	}
	needUnlock := unlockEst.Earliest.Height

	covering := 0
	var bestDisc uint16
	coveringEscrow := new(big.Int)
	const maxScan uint64 = 64
	scanned := uint64(0)
	scanStart := time.Now()
	for id := bidCount; id > 0 && scanned < maxScan; id-- {
		// Bids are only information here, so a long list must not eat the startup timeout.
		if !v.cfg.RequireCoveringBid && time.Since(scanStart) > v.cfg.BidScanBudget {
			break
		}
		scanned++
		bidHex, err := v.ethCall(ctx, v.deskAddr, selBid+padUintArg(id))
		if err != nil {
			return DeskSnapshot{}, fmt.Errorf("read UnlockDesk.bid(%d): %w", id, err)
		}
		b, err := deskcheck.DecodeBid(bidHex)
		if err != nil {
			return DeskSnapshot{}, err
		}
		if b.Active && b.LockByte == 3 && b.Escrow != nil && b.Escrow.Sign() > 0 && b.MaxUnlockHeight >= needUnlock {
			covering++
			coveringEscrow.Add(coveringEscrow, b.Escrow)
			if bestDisc == 0 || b.DiscountBPS < bestDisc {
				bestDisc = b.DiscountBPS
			}
		}
	}

	var warn string
	if covering == 0 {
		warn = fmt.Sprintf("0 active Lock-3 bids cover rounded unlock height %d (epoch %d); tranches can still be held to maturity", needUnlock, unlockEst.Earliest.Epoch)
		if v.cfg.RequireCoveringBid {
			return DeskSnapshot{}, refuse("require-covering-bid: " + warn)
		}
	}

	return DeskSnapshot{
		CheckedAt:         now,
		ChainID:           9,
		Head:              head,
		CurrentEpoch:      unlockEst.Earliest.Epoch,
		NextRoundedUnlock: needUnlock,
		SalesPaused:       false,
		BidCount:          bidCount,
		CoveringLock3Bids: covering,
		BestDiscountBPS:   bestDisc,
		TotalEscrowWei:    totalEscrow,
		CoveringEscrowWei: coveringEscrow,
		CoverageWarning:   warn,
	}, nil
}

// CheckMiner verifies that miner is a plain Cyprus-1 Quai-ledger wallet: not a contract,
// not a Qi address and not the desk. UnlockDesk v2 refuses contract tranche owners, so a
// contract payout could lock a reward that nobody can sell.
func (v *Verifier) CheckMiner(ctx context.Context, miner deskcheck.Address, now time.Time) (MinerSnapshot, error) {
	if IsPlaceholderAddress(miner) || miner == v.deskAddr {
		return MinerSnapshot{}, errors.New("miner payout address cannot be zero, a placeholder or UnlockDesk")
	}
	if miner[0] != 0x00 || miner[1]&0x80 != 0 {
		return MinerSnapshot{}, errors.New("miner payout must be a Cyprus-1 Quai-ledger address (0x000..0x007)")
	}

	v.mu.Lock()
	cached, ok := v.minerCache[miner]
	v.mu.Unlock()
	if ok && !now.Before(cached.CheckedAt) && now.Sub(cached.CheckedAt) < v.cfg.MinerTTL {
		return cached, nil
	}

	isContract, err := v.minerIsContract(ctx, miner, now)
	if err != nil {
		// Transient RPC grace ONLY for a failed read, and only for a wallet that was already verified.
		if !errors.Is(err, errRefused) && ok && !now.Before(cached.CheckedAt) && now.Sub(cached.CheckedAt) < v.cfg.MinerTTL+v.cfg.TransientGrace {
			return cached, nil
		}
		return MinerSnapshot{}, err
	}
	if isContract {
		v.mu.Lock()
		delete(v.minerCache, miner)
		v.mu.Unlock()
		return MinerSnapshot{}, fmt.Errorf("miner payout %s is a smart contract; UnlockDesk v2 requires a plain Cyprus-1 wallet", ChecksumAddress(miner))
	}

	snap := MinerSnapshot{Miner: miner, CheckedAt: now}
	v.mu.Lock()
	v.minerCache[miner] = snap
	v.mu.Unlock()
	return snap, nil
}

func (v *Verifier) minerIsContract(ctx context.Context, miner deskcheck.Address, now time.Time) (bool, error) {
	if err := v.verifyImmutableCodes(ctx, now); err != nil {
		return false, err
	}
	code, err := v.readString(ctx, "quai_getCode", ChecksumAddress(miner), "latest")
	if err != nil {
		return false, fmt.Errorf("verify miner wallet code: %w", err)
	}
	return code != "0x" && code != "0x0", nil
}
