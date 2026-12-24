package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/big"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dominant-strategies/go-quai/common"
	"github.com/dominant-strategies/go-quai/core"
	"github.com/dominant-strategies/go-quai/core/types"
	"github.com/dominant-strategies/go-quai/internal/deskcheck"
	"github.com/dominant-strategies/go-quai/internal/passcheck"
	"github.com/dominant-strategies/go-quai/internal/tui"
	"golang.org/x/term"
)

type lock3Runtime struct {
	verifier    *passcheck.Verifier
	desk        common.Address
	delegate    *common.Address
	defaultLock uint8
	requirePass bool
	bus         *tui.Bus
	published   atomic.Uint64
	deskOK      atomic.Bool
}

type lock3Flags struct {
	enabled            *bool
	rpcURL             *string
	localDevRPC        *bool
	deskAddr           *string
	deskCodeHash       *string
	delegateAddr       *string
	defaultLock        *uint
	passAddr           *string
	passCodeHash       *string
	requireCoveringBid *bool
	enableTUI          *bool
	disableTUI         *bool
	tuiTheme           *string
}

func registerLock3Flags(fs *flag.FlagSet) lock3Flags {
	return lock3Flags{
		enabled:            fs.Bool("lock3", false, "enable Hartii Lock-3 UnlockDesk v2 routing + on-chain 100 QUAI/30d pass verification"),
		rpcURL:             fs.String("rpc", passcheck.DefaultRPC, "HTTPS Cyprus-1 JSON-RPC endpoint for UnlockDesk & SubscriptionPlan verification"),
		localDevRPC:        fs.Bool("local-dev-rpc", false, "allow loopback http:// RPC for local test harnesses only"),
		deskAddr:           fs.String("lockup-contract", passcheck.DefaultUnlockDesk, "Cyprus-1 UnlockDesk v2 contract address"),
		deskCodeHash:       fs.String("lockup-codehash", passcheck.DefaultUnlockDeskCodeHash, "pinned UnlockDesk v2 runtime keccak256 codehash"),
		delegateAddr:       fs.String("lockup-delegate", "", "optional 20-byte Cyprus-1 Quai-ledger lockup delegate"),
		defaultLock:        fs.Uint("default-lock", 3, "lockup byte (1=3m, 2=6m, 3=12m) applied to workers in -lock3 mode when worker password omits lock="),
		passAddr:           fs.String("pass-contract", passcheck.DefaultPlanAddress, "Cyprus-1 SubscriptionPlan (100 QUAI / 30d) contract address"),
		passCodeHash:       fs.String("pass-codehash", passcheck.DefaultPlanCodeHash, "pinned SubscriptionPlan runtime keccak256 codehash"),
		requireCoveringBid: fs.Bool("require-covering-bid", false, "fail closed when 0 active Lock-3 standing bids cover the current epoch unlock height"),
		enableTUI:          fs.Bool("tui", false, "render the interactive Hartii Camel Terminal UI when stdout is a TTY"),
		disableTUI:         fs.Bool("no-tui", false, "disable interactive Hartii Camel TUI (plain structured logs)"),
		tuiTheme:           fs.String("tui-theme", "cobalt-dark", "Hartii Camel TUI theme: cobalt-dark | cobalt-light | mono | no-color"),
	}
}

func expandHartiiSubcommand(args []string) ([]string, bool, error) {
	if len(args) == 0 {
		return args, false, nil
	}
	switch args[0] {
	case "check-pass":
		return nil, true, runCheckPassCLI(args[1:])
	case "tui-preview":
		return nil, true, runTUIPreviewCLI(args[1:])
	case "lock3":
		// Convenient 1-command preset: enables -lock3, -auto-anchor, -publish-stock-workshares, -sustained-publication, -tui
		rest := args[1:]
		hasFlag := func(names ...string) bool {
			for _, a := range rest {
				for _, n := range names {
					if a == "-"+n || a == "--"+n || strings.HasPrefix(a, "-"+n+"=") || strings.HasPrefix(a, "--"+n+"=") {
						return true
					}
				}
			}
			return false
		}
		preset := []string{"-lock3"}
		if !hasFlag("auto-anchor", "prime-knot-hash", "discover-anchor") {
			preset = append(preset, "-auto-anchor")
		}
		if !hasFlag("publish-stock-workshares", "discover-anchor") {
			preset = append(preset, "-publish-stock-workshares")
		}
		if !hasFlag("sustained-publication", "publish-sha-budget", "publish-scrypt-budget", "publish-kawpow-budget", "discover-anchor") {
			preset = append(preset, "-sustained-publication")
		}
		if !hasFlag("sha", "scrypt", "kawpow", "discover-anchor") {
			preset = append(preset, "-sha", "127.0.0.1:3333")
		}
		if !hasFlag("tui", "no-tui") {
			preset = append(preset, "-tui")
		}
		return append(preset, rest...), false, nil
	default:
		return args, false, nil
	}
}

func runCheckPassCLI(args []string) error {
	fs := flag.NewFlagSet("check-pass", flag.ContinueOnError)
	minerStr := fs.String("miner", "", "Cyprus-1 Quai miner payout address (0x000..0x007) to check 100 QUAI / 30d pass status")
	rpcURL := fs.String("rpc", passcheck.DefaultRPC, "HTTPS Cyprus-1 JSON-RPC endpoint")
	localDev := fs.Bool("local-dev-rpc", false, "allow loopback http:// RPC")
	asJSON := fs.Bool("json", false, "print machine-readable JSON output")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := passcheck.DefaultConfig()
	v, err := passcheck.NewVerifier(*rpcURL, *localDev, cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	now := time.Now().UTC()

	deskSnap, err := v.CheckDesk(ctx, now)
	if err != nil {
		return fmt.Errorf("UnlockDesk v2 check failed: %w", err)
	}

	type outShape struct {
		OK                bool   `json:"ok"`
		ChainID           uint64 `json:"chain_id"`
		Head              uint64 `json:"head"`
		Epoch             uint32 `json:"epoch"`
		NextRoundedUnlock uint64 `json:"next_rounded_unlock"`
		UnlockDesk        string `json:"unlock_desk"`
		CoveringLock3Bids int    `json:"covering_lock3_bids"`
		BestDiscountBPS   uint16 `json:"best_discount_bps"`
		TotalEscrowQUAI   string `json:"total_escrow_quai"`
		CoverageWarning   string `json:"coverage_warning,omitempty"`
		PlanAddress       string `json:"plan_address"`
		PlanFee           string `json:"plan_fee"`
		Miner             string `json:"miner,omitempty"`
		PassActive        *bool  `json:"pass_active,omitempty"`
		PaidUntilUTC      string `json:"paid_until_utc,omitempty"`
		RemainingHours    float64 `json:"remaining_hours,omitempty"`
		SubscribeURL      string `json:"subscribe_url"`
		SubscribeHPAYURL  string `json:"subscribe_hpay_url"`
	}

	weiToQuai := func(w *big.Int) string {
		if w == nil {
			return "0"
		}
		q := new(big.Float).Quo(new(big.Float).SetInt(w), big.NewFloat(1e18))
		return q.Text('f', 2)
	}

	out := outShape{
		OK:                true,
		ChainID:           deskSnap.ChainID,
		Head:              deskSnap.Head,
		Epoch:             deskSnap.CurrentEpoch,
		NextRoundedUnlock: deskSnap.NextRoundedUnlock,
		UnlockDesk:        passcheck.DefaultUnlockDesk,
		CoveringLock3Bids: deskSnap.CoveringLock3Bids,
		BestDiscountBPS:   deskSnap.BestDiscountBPS,
		TotalEscrowQUAI:   weiToQuai(deskSnap.TotalEscrowWei),
		CoverageWarning:   deskSnap.CoverageWarning,
		PlanAddress:       passcheck.DefaultPlanAddress,
		PlanFee:           "100 QUAI / 30 days (gas refunded)",
		SubscribeURL:      passcheck.SubscribeWebURL,
		SubscribeHPAYURL:  passcheck.SubscribeHPAYURL,
	}

	var passErr error
	if strings.TrimSpace(*minerStr) != "" {
		addr, err := passcheck.ParseCyprus1QuaiAddress(*minerStr)
		if err != nil {
			return fmt.Errorf("invalid -miner address: %w", err)
		}
		out.Miner = passcheck.ChecksumAddress(addr)
		pSnap, err := v.CheckMinerPass(ctx, addr, now)
		active := err == nil && pSnap.Active
		out.PassActive = &active
		if !pSnap.PaidUntil.IsZero() && pSnap.PaidUntil.Unix() > 0 {
			out.PaidUntilUTC = pSnap.PaidUntil.Format(time.RFC3339)
			out.RemainingHours = pSnap.Remaining(now).Hours()
		}
		if err != nil {
			out.OK = false
			passErr = err
		}
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return passErr
	}

	fmt.Printf("Hartii Nodeless Lock-3 Pre-Flight (%s)\n", version)
	fmt.Printf("  Cyprus-1 Head      : #%d (epoch %d -> rounded Lock-3 unlock #%d)\n", out.Head, out.Epoch, out.NextRoundedUnlock)
	fmt.Printf("  UnlockDesk v2      : %s (codehash verified, salesPaused=false)\n", out.UnlockDesk)
	fmt.Printf("  Standing Liquidity : %s QUAI total escrow | %d covering Lock-3 bid(s) (best discount %.2f%%)\n",
		out.TotalEscrowQUAI, out.CoveringLock3Bids, float64(out.BestDiscountBPS)/100.0)
	if out.CoverageWarning != "" {
		fmt.Printf("  Liquidity Notice   : %s\n", out.CoverageWarning)
	}
	fmt.Printf("  Subscription Plan  : %s (%s)\n", out.PlanAddress, out.PlanFee)
	if out.Miner != "" && out.PassActive != nil {
		if *out.PassActive {
			fmt.Printf("  Miner Pass Status  : ACTIVE for %s (paid until %s, %.1fh left)\n", out.Miner, out.PaidUntilUTC, out.RemainingHours)
		} else {
			fmt.Printf("  Miner Pass Status  : INACTIVE for %s\n", out.Miner)
			fmt.Printf("  Activate Pass      : %s\n", out.SubscribeURL)
			fmt.Printf("  Direct HPAY Link   : %s\n", out.SubscribeHPAYURL)
			return passErr
		}
	}
	return nil
}

func runTUIPreviewCLI(args []string) error {
	fs := flag.NewFlagSet("tui-preview", flag.ContinueOnError)
	theme := fs.String("theme", "cobalt-dark", "cobalt-dark | cobalt-light | mono | no-color")
	width := fs.Int("width", 92, "frame width")
	ascii := fs.Bool("ascii", false, "7-bit ASCII sprites")
	halt := fs.Bool("halt", false, "render fail-closed pass/desk halt state")
	if err := fs.Parse(args); err != nil {
		return err
	}
	bus := tui.NewBus(64)
	defer bus.Close()
	now := time.Now().UTC()
	st := tui.Status{
		Tip:            11744168,
		TipAgeSeconds:  3,
		QuorumOK:       true,
		QuorumPeers:    6,
		QuorumRequired: 2,
		DeskOK:         !*halt,
		StratumReady:   !*halt,
		Halted:         *halt,
		Published:      12,
	}
	reason := ""
	if *halt {
		reason = "Nodeless Lock-3 Pass (100 QUAI / 30d) inactive — subscribe at hartiilabs.com/miner/#nodeless"
	}
	bus.Emit(tui.Event{Kind: tui.Snapshot, At: now, Status: st, Reason: reason})
	var v tui.View
	lines := v.Frame(bus.Latest(), tui.Options{Mode: tui.Static, Theme: *theme, ASCII: *ascii, Width: *width}, now)
	fmt.Println(strings.Join(lines, "\n"))
	return nil
}

func initLock3Runtime(ctx context.Context, lf lock3Flags, initialPayout string) (*lock3Runtime, func(), error) {
	if lf.enabled == nil || !*lf.enabled {
		return nil, func() {}, nil
	}
	if *lf.defaultLock < 1 || *lf.defaultLock > 3 {
		return nil, nil, errors.New("-default-lock in -lock3 mode must be 1, 2 or 3")
	}
	deskParsed, err := passcheck.ParseCyprus1QuaiAddress(*lf.deskAddr)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid -lockup-contract: %w", err)
	}
	deskCommon := common.BytesToAddress(deskParsed[:], zone)

	var delegateCommon *common.Address
	if strings.TrimSpace(*lf.delegateAddr) != "" {
		delParsed, err := passcheck.ParseCyprus1QuaiAddress(*lf.delegateAddr)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid -lockup-delegate: %w", err)
		}
		d := common.BytesToAddress(delParsed[:], zone)
		delegateCommon = &d
	}

	cfg := passcheck.DefaultConfig()
	cfg.DeskAddress = *lf.deskAddr
	cfg.DeskCodeHash = *lf.deskCodeHash
	cfg.PlanAddress = *lf.passAddr
	cfg.PlanCodeHash = *lf.passCodeHash
	cfg.RequirePass = true
	cfg.RequireCoveringBid = *lf.requireCoveringBid

	verifier, err := passcheck.NewVerifier(*lf.rpcURL, *lf.localDevRPC, cfg)
	if err != nil {
		return nil, nil, err
	}

	// Mandatory fail-closed startup check of Cyprus-1 chainId, UnlockDesk v2 codehash & salesPaused
	startCtx, cancelStart := context.WithTimeout(ctx, 12*time.Second)
	snap, err := verifier.CheckDesk(startCtx, time.Now().UTC())
	cancelStart()
	if err != nil {
		return nil, nil, fmt.Errorf("Lock-3 startup verification failed: %w", err)
	}
	log.Printf("Lock-3 UnlockDesk v2 verified at #%d (epoch %d): %d covering Lock-3 bid(s), total escrow=%s wei",
		snap.Head, snap.CurrentEpoch, snap.CoveringLock3Bids, snap.TotalEscrowWei.String())
	if snap.CoverageWarning != "" {
		log.Printf("Lock-3 liquidity warning: %s", snap.CoverageWarning)
	}

	// If operator supplied -payout at startup, verify their 100 QUAI / 30d pass immediately before P2P bootstrap.
	if strings.TrimSpace(initialPayout) != "" {
		minerAddr, err := passcheck.ParseCyprus1QuaiAddress(initialPayout)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid Lock-3 -payout: %w", err)
		}
		pCtx, cancelP := context.WithTimeout(ctx, 10*time.Second)
		pSnap, err := verifier.CheckMinerPass(pCtx, minerAddr, time.Now().UTC())
		cancelP()
		if err != nil {
			return nil, nil, err
		}
		log.Printf("Hartii Nodeless Pass ACTIVE for %s until %s (%.1fh remaining)",
			passcheck.ChecksumAddress(minerAddr), pSnap.PaidUntil.Format(time.RFC3339), pSnap.Remaining(time.Now().UTC()).Hours())
	}

	var bus *tui.Bus
	useTUI := lf.enableTUI != nil && *lf.enableTUI && (lf.disableTUI == nil || !*lf.disableTUI) && term.IsTerminal(int(os.Stdout.Fd()))
	if useTUI {
		bus = tui.NewBus(tui.DefaultBusCapacity)
	}

	rt := &lock3Runtime{
		verifier:    verifier,
		desk:        deskCommon,
		delegate:    delegateCommon,
		defaultLock: uint8(*lf.defaultLock),
		requirePass: true,
		bus:         bus,
	}
	rt.deskOK.Store(true)

	bgCtx, stopBG := context.WithCancel(ctx)
	doneBG := make(chan struct{})
	go func() {
		defer close(doneBG)
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				c, cancel := context.WithTimeout(bgCtx, 10*time.Second)
				_, err := rt.verifier.CheckDesk(c, time.Now().UTC())
				cancel()
				if err != nil {
					rt.deskOK.Store(false)
					if rt.bus != nil {
						rt.bus.Emit(tui.Event{Kind: tui.DeskFail, At: time.Now().UTC(), Reason: err.Error()})
					}
					log.Printf("Lock-3 desk monitor halted issuance: %v", err)
				} else {
					rt.deskOK.Store(true)
				}
			}
		}
	}()

	var doneTUI chan struct{}
	if bus != nil {
		doneTUI = make(chan struct{})
		opt := tui.Options{
			Mode:  tui.Interactive,
			Theme: *lf.tuiTheme,
			Size: func() (int, int) {
				w, h, err := term.GetSize(int(os.Stdout.Fd()))
				if err != nil {
					return 92, 26
				}
				return w, h
			},
		}
		go func() {
			defer close(doneTUI)
			_ = tui.Run(bgCtx, bus, os.Stdout, opt)
		}()
	}

	cleanup := func() {
		stopBG()
		<-doneBG
		if bus != nil {
			bus.Close()
			if doneTUI != nil {
				<-doneTUI
			}
		}
	}
	return rt, cleanup, nil
}

func (rt *lock3Runtime) EffectiveLock(workerLock uint8) uint8 {
	if rt == nil {
		return workerLock
	}
	if workerLock == 0 {
		return rt.defaultLock
	}
	return workerLock
}

func (rt *lock3Runtime) AuthorizeWorker(payout common.Address, now time.Time) error {
	if rt == nil {
		return nil
	}
	if !rt.deskOK.Load() {
		return errors.New("UnlockDesk v2 safety monitor is halted")
	}
	if payout.IsInQiLedgerScope() || payout.Equal(common.Zero) || payout.Equal(rt.desk) {
		return errors.New("Lock-3 requires a Cyprus-1 Quai-ledger EOA worker username (0x000..0x007)")
	}
	var addr deskcheck.Address
	copy(addr[:], payout.Bytes())
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_, err := rt.verifier.CheckMinerPass(ctx, addr, now)
	if err != nil {
		if rt.bus != nil {
			rt.bus.Emit(tui.Event{Kind: tui.Rejected, At: now, Reason: err.Error()})
		}
		return err
	}
	return nil
}

func (rt *lock3Runtime) VerifySolved(work *types.WorkObject, payout common.Address, lock uint8) error {
	if rt == nil {
		return nil
	}
	if work == nil || work.WorkObjectHeader() == nil {
		return errors.New("nil solved workshare")
	}
	return core.VerifyLock3HeaderData(work.WorkObjectHeader(), payout, lock, &rt.desk, rt.delegate)
}

func (rt *lock3Runtime) EmitSnapshot(tip uint64, tipAgeSec uint64, ready bool) {
	if rt == nil || rt.bus == nil {
		return
	}
	deskOK := rt.deskOK.Load()
	rt.bus.Emit(tui.Event{
		Kind: tui.Snapshot,
		At:   time.Now().UTC(),
		Status: tui.Status{
			Tip:            tip,
			TipAgeSeconds:  tipAgeSec,
			QuorumOK:       ready,
			QuorumPeers:    2,
			QuorumRequired: 2,
			DeskOK:         deskOK,
			StratumReady:   ready && deskOK,
			Published:      rt.published.Load(),
		},
	})
}

func (rt *lock3Runtime) EmitShare(kind tui.Kind, algo string) {
	if rt == nil {
		return
	}
	if kind == tui.Published {
		rt.published.Add(1)
	}
	if rt.bus != nil {
		rt.bus.Emit(tui.Event{Kind: kind, At: time.Now().UTC(), Algorithm: algo})
	}
}
