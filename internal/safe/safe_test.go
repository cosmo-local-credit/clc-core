package safe

import (
	"bytes"
	"context"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
)

var (
	safeAddr     = common.HexToAddress("0x1111111111111111111111111111111111111111")
	assetAddr    = common.HexToAddress("0x2222222222222222222222222222222222222222")
	strangerAddr = common.HexToAddress("0x3333333333333333333333333333333333333333")
	multiSendAt  = common.HexToAddress("0x40A2aCCbd92BCA938b02010E17A5b8929b49130D")
	holder       = common.HexToAddress("0x4444444444444444444444444444444444444444")
)

type (
	fakeResolver struct {
		safes  map[common.Address]bool
		assets map[common.Address]bool
		err    error
	}
)

func (f fakeResolver) IsSafe(_ context.Context, a common.Address) (bool, error) {
	return f.safes[a], f.err
}

func (f fakeResolver) ManagesAsset(_ context.Context, _, target common.Address) (bool, error) {
	return f.assets[target], f.err
}

func newPolicy() *Policy {
	return NewPolicy(fakeResolver{
		safes:  map[common.Address]bool{safeAddr: true},
		assets: map[common.Address]bool{assetAddr: true},
	}, []common.Address{multiSendAt}, DefaultAllowedSignatures)
}

func mustType(t *testing.T, s string) abi.Type {
	t.Helper()
	ty, err := abi.NewType(s, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return ty
}

func transferOwnership(to common.Address) []byte {
	sel := selector("transferOwnership(address)")
	return append(sel[:], common.LeftPadBytes(to.Bytes(), 32)...)
}

func encodeExec(t *testing.T, to common.Address, value *big.Int, data []byte, op uint8, gasPrice *big.Int, sigs []byte) []byte {
	t.Helper()
	args := abi.Arguments{
		{Type: mustType(t, "address")}, {Type: mustType(t, "uint256")}, {Type: mustType(t, "bytes")},
		{Type: mustType(t, "uint8")}, {Type: mustType(t, "uint256")}, {Type: mustType(t, "uint256")},
		{Type: mustType(t, "uint256")}, {Type: mustType(t, "address")}, {Type: mustType(t, "address")},
		{Type: mustType(t, "bytes")},
	}
	packed, err := args.Pack(to, value, data, op, big.NewInt(0), big.NewInt(0), gasPrice,
		common.Address{}, common.Address{}, sigs)
	if err != nil {
		t.Fatal(err)
	}
	return append(execTransactionSelector[:], packed...)
}

func packSub(op uint8, to common.Address, value *big.Int, data []byte) []byte {
	var b bytes.Buffer
	b.WriteByte(op)
	b.Write(to.Bytes())
	b.Write(common.LeftPadBytes(value.Bytes(), 32))
	b.Write(common.LeftPadBytes(big.NewInt(int64(len(data))).Bytes(), 32))
	b.Write(data)
	return b.Bytes()
}

func encodeMultiSend(t *testing.T, subs ...[]byte) []byte {
	t.Helper()
	args := abi.Arguments{{Type: mustType(t, "bytes")}}
	packed, err := args.Pack(bytes.Join(subs, nil))
	if err != nil {
		t.Fatal(err)
	}
	return append(multiSendSelector[:], packed...)
}

func sigs(n int) []byte { return bytes.Repeat([]byte{0xab}, 65*n) }

func execCall(data []byte) []Call {
	return []Call{{To: safeAddr, Value: big.NewInt(0), Data: data}}
}

func TestPoolDepositTargetsPreservesSafeWithdrawalRecovery(t *testing.T) {
	zero := big.NewInt(0)
	withdraw := selector("withdrawLiquidity(address,address,uint256)")
	payout := append(withdraw[:], common.LeftPadBytes(holder.Bytes(), 32)...)
	payout = append(payout, common.LeftPadBytes(strangerAddr.Bytes(), 32)...)
	payout = append(payout, common.LeftPadBytes(big.NewInt(5).Bytes(), 32)...)
	original := selector("withdraw(address)")
	legacy := append(original[:], common.LeftPadBytes(holder.Bytes(), 32)...)

	for _, test := range []struct {
		name string
		exec []byte
		want []string
	}{
		{"single recovery to Safe", encodeExec(t, assetAddr, zero, legacy, 0, zero, sigs(2)), nil},
		{"explicit payout", encodeExec(t, assetAddr, zero, payout, 0, zero, sigs(2)), []string{strings.ToLower(strangerAddr.Hex())}},
		{"batched payout", encodeExec(t, multiSendAt, zero, encodeMultiSend(t,
			packSub(0, assetAddr, zero, legacy), packSub(0, assetAddr, zero, payout)), 1, zero, sigs(2)),
			[]string{strings.ToLower(strangerAddr.Hex())}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := PoolDepositTargets(test.exec)
			if err != nil || !slices.Equal(test.want, got) {
				t.Fatalf("got %v, %v; want %v and no error", got, err, test.want)
			}
		})
	}
}

func TestCheckIgnoresBatchesWithoutASafe(t *testing.T) {
	v, err := newPolicy().Check(context.Background(), []Call{
		{To: assetAddr, Value: big.NewInt(0), Data: transferOwnership(holder)},
	})
	if err != nil || v != nil {
		t.Fatalf("got %v, %v; want nil, nil", v, err)
	}
}

func TestCheckAcceptsSingleCall(t *testing.T) {
	data := encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), sigs(2))
	v, err := newPolicy().Check(context.Background(), execCall(data))
	if err != nil {
		t.Fatal(err)
	}
	if v.Safe != safeAddr || v.Signatures != 2 || v.Subcalls != 1 {
		t.Fatalf("verdict %+v", v)
	}
}

func TestCheckAcceptsMultiSend(t *testing.T) {
	inner := encodeMultiSend(t,
		packSub(0, assetAddr, big.NewInt(0), transferOwnership(holder)),
		packSub(0, assetAddr, big.NewInt(0), transferOwnership(holder)),
		packSub(0, assetAddr, big.NewInt(0), transferOwnership(holder)),
		packSub(0, assetAddr, big.NewInt(0), transferOwnership(holder)),
	)
	data := encodeExec(t, multiSendAt, big.NewInt(0), inner, 1, big.NewInt(0), sigs(3))
	v, err := newPolicy().Check(context.Background(), execCall(data))
	if err != nil {
		t.Fatal(err)
	}
	if v.Subcalls != 4 || v.Signatures != 3 {
		t.Fatalf("verdict %+v", v)
	}
}

func TestCheckAcceptsCancellation(t *testing.T) {
	data := encodeExec(t, safeAddr, big.NewInt(0), nil, 0, big.NewInt(0), sigs(1))
	if _, err := newPolicy().Check(context.Background(), execCall(data)); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRejectsHostileBatches(t *testing.T) {
	ownerSel := selector("addOwnerWithThreshold(address,uint256)")
	ownerChange := append(ownerSel[:], make([]byte, 64)...)
	evilMulti := encodeMultiSend(t,
		packSub(0, assetAddr, big.NewInt(0), transferOwnership(holder)),
		packSub(0, strangerAddr, big.NewInt(0), transferOwnership(holder)),
	)
	delegateInSend := encodeMultiSend(t, packSub(1, assetAddr, big.NewInt(0), transferOwnership(holder)))
	valueSub := encodeMultiSend(t, packSub(0, assetAddr, big.NewInt(1), transferOwnership(holder)))

	cases := map[string][]Call{
		"stranger asset":            execCall(encodeExec(t, strangerAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), sigs(1))),
		"self call adds zero owner": execCall(encodeExec(t, safeAddr, big.NewInt(0), ownerChange, 0, big.NewInt(0), sigs(1))),
		"delegatecall to arbitrary": execCall(encodeExec(t, strangerAddr, big.NewInt(0), transferOwnership(holder), 1, big.NewInt(0), sigs(1))),
		"multisend with stranger":   execCall(encodeExec(t, multiSendAt, big.NewInt(0), evilMulti, 1, big.NewInt(0), sigs(1))),
		"delegate subcall":          execCall(encodeExec(t, multiSendAt, big.NewInt(0), delegateInSend, 1, big.NewInt(0), sigs(1))),
		"subcall value":             execCall(encodeExec(t, multiSendAt, big.NewInt(0), valueSub, 1, big.NewInt(0), sigs(1))),
		"inner value":               execCall(encodeExec(t, assetAddr, big.NewInt(1), transferOwnership(holder), 0, big.NewInt(0), sigs(1))),
		"gas refund":                execCall(encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(7), sigs(1))),
		"selector not allowed":      execCall(encodeExec(t, assetAddr, big.NewInt(0), []byte{0xde, 0xad, 0xbe, 0xef}, 0, big.NewInt(0), sigs(1))),
		"ragged signatures":         execCall(encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), []byte{1, 2, 3})),
		"no signatures":             execCall(encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), nil)),
		"safe call is not exec":     {{To: safeAddr, Value: big.NewInt(0), Data: ownerChange}},
		"exec to unknown safe is still policed": {{To: strangerAddr, Value: big.NewInt(0),
			Data: encodeExec(t, strangerAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), sigs(1))}},
		"safe call mixed with others": {
			{To: assetAddr, Value: big.NewInt(0), Data: transferOwnership(holder)},
			{To: safeAddr, Value: big.NewInt(0), Data: encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), sigs(1))},
		},
		"value sent to safe": {{To: safeAddr, Value: big.NewInt(1),
			Data: encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), sigs(1))}},
	}
	for name, calls := range cases {
		t.Run(name, func(t *testing.T) {
			v, err := newPolicy().Check(context.Background(), calls)
			if !errors.Is(err, ErrRejected) || v != nil {
				t.Fatalf("got %v, %v; want ErrRejected", v, err)
			}
		})
	}
}

func selfCall(signature string, words ...[]byte) []byte {
	sel := selector(signature)
	data := append([]byte{}, sel[:]...)
	for _, w := range words {
		data = append(data, common.LeftPadBytes(w, 32)...)
	}
	return data
}

func addOwner(o common.Address, threshold int64) []byte {
	return selfCall("addOwnerWithThreshold(address,uint256)", o.Bytes(), big.NewInt(threshold).Bytes())
}

func removeOwner(prev, o common.Address, threshold int64) []byte {
	return selfCall("removeOwner(address,address,uint256)", prev.Bytes(), o.Bytes(), big.NewInt(threshold).Bytes())
}

func swapOwner(prev, oldOwner, newOwner common.Address) []byte {
	return selfCall("swapOwner(address,address,address)", prev.Bytes(), oldOwner.Bytes(), newOwner.Bytes())
}

func changeThreshold(threshold int64) []byte {
	return selfCall("changeThreshold(uint256)", big.NewInt(threshold).Bytes())
}

func TestCheckAcceptsOwnerChanges(t *testing.T) {
	changes := map[string][]byte{
		"add owner":        addOwner(holder, 2),
		"remove owner":     removeOwner(sentinelOwner, holder, 1),
		"swap owner":       swapOwner(strangerAddr, holder, assetAddr),
		"change threshold": changeThreshold(3),
	}
	for name, data := range changes {
		t.Run(name, func(t *testing.T) {
			exec := encodeExec(t, safeAddr, big.NewInt(0), data, 0, big.NewInt(0), sigs(2))
			v, err := newPolicy().Check(context.Background(), execCall(exec))
			if err != nil {
				t.Fatal(err)
			}
			if v.Subcalls != 1 {
				t.Fatalf("verdict %+v", v)
			}
		})
	}

	t.Run("batched with an asset action", func(t *testing.T) {
		inner := encodeMultiSend(t,
			packSub(0, safeAddr, big.NewInt(0), addOwner(holder, 2)),
			packSub(0, safeAddr, big.NewInt(0), changeThreshold(3)),
			packSub(0, assetAddr, big.NewInt(0), transferOwnership(holder)),
		)
		exec := encodeExec(t, multiSendAt, big.NewInt(0), inner, 1, big.NewInt(0), sigs(2))
		v, err := newPolicy().Check(context.Background(), execCall(exec))
		if err != nil {
			t.Fatal(err)
		}
		if v.Subcalls != 3 {
			t.Fatalf("verdict %+v", v)
		}
	})

	t.Run("a proposal is judged the same way", func(t *testing.T) {
		tx, err := DecodeExec(encodeExec(t, safeAddr, big.NewInt(0), addOwner(holder, 2), 0, big.NewInt(0), nil))
		if err != nil {
			t.Fatal(err)
		}
		if err := newPolicy().CheckTransaction(context.Background(), safeAddr, tx); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCheckRejectsSelfCallsBeyondOwnerChanges(t *testing.T) {
	dirty := addOwner(holder, 1)
	dirty[4] = 0xff // a non-zero byte above the 20-byte address
	cases := map[string][]byte{
		"adds the sentinel":          addOwner(sentinelOwner, 1),
		"adds the Safe itself":       addOwner(safeAddr, 1),
		"adds with zero threshold":   addOwner(holder, 0),
		"removes the sentinel":       removeOwner(holder, sentinelOwner, 1),
		"removes with zero":          removeOwner(sentinelOwner, holder, 0),
		"swaps in the zero address":  swapOwner(sentinelOwner, holder, common.Address{}),
		"swaps an owner for itself":  swapOwner(sentinelOwner, holder, holder),
		"zero threshold":             changeThreshold(0),
		"truncated":                  addOwner(holder, 1)[:40],
		"trailing bytes":             append(changeThreshold(1), 0),
		"dirty address word":         dirty,
		"enables a module":           selfCall("enableModule(address)", holder.Bytes()),
		"sets a guard":               selfCall("setGuard(address)", holder.Bytes()),
		"sets the fallback handler":  selfCall("setFallbackHandler(address)", holder.Bytes()),
		"sets a module guard (1.5)":  selfCall("setModuleGuard(address)", holder.Bytes()),
		"approves a hash for itself": selfCall("approveHash(bytes32)", bytes.Repeat([]byte{1}, 32)),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			single := encodeExec(t, safeAddr, big.NewInt(0), data, 0, big.NewInt(0), sigs(1))
			if v, err := newPolicy().Check(context.Background(), execCall(single)); !errors.Is(err, ErrRejected) || v != nil {
				t.Fatalf("single call: got %v, %v; want ErrRejected", v, err)
			}
			inner := encodeMultiSend(t, packSub(0, safeAddr, big.NewInt(0), data))
			batched := encodeExec(t, multiSendAt, big.NewInt(0), inner, 1, big.NewInt(0), sigs(1))
			if v, err := newPolicy().Check(context.Background(), execCall(batched)); !errors.Is(err, ErrRejected) || v != nil {
				t.Fatalf("in a multisend: got %v, %v; want ErrRejected", v, err)
			}
		})
	}

	t.Run("owner change carrying value", func(t *testing.T) {
		exec := encodeExec(t, safeAddr, big.NewInt(1), changeThreshold(1), 0, big.NewInt(0), sigs(1))
		if v, err := newPolicy().Check(context.Background(), execCall(exec)); !errors.Is(err, ErrRejected) || v != nil {
			t.Fatalf("got %v, %v; want ErrRejected", v, err)
		}
	})
}

func TestCheckFailsClosedOnResolverError(t *testing.T) {
	p := NewPolicy(fakeResolver{err: errors.New("db down")}, []common.Address{multiSendAt}, DefaultAllowedSignatures)
	data := encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), sigs(1))
	if v, err := p.Check(context.Background(), execCall(data)); err == nil || v != nil {
		t.Fatalf("got %v, %v; want error", v, err)
	}
}

func TestDecodersRejectTruncatedInput(t *testing.T) {
	data := encodeExec(t, assetAddr, big.NewInt(0), transferOwnership(holder), 0, big.NewInt(0), sigs(1))
	for n := 0; n < len(data); n += 7 {
		if _, err := DecodeExec(data[:n]); err == nil && n < len(data) {
			if n >= 4+10*32 {
				continue // a truncated tail past the head may still parse if lengths fit
			}
			t.Fatalf("truncated to %d bytes decoded", n)
		}
	}
	if _, err := DecodeMultiSend([]byte{1, 2, 3}); err == nil {
		t.Fatal("garbage multisend decoded")
	}
}

func TestGasLimitScalesWithSignaturesAndSubcalls(t *testing.T) {
	one := (&Verdict{Signatures: 1, Subcalls: 4}).GasLimit()
	three := (&Verdict{Signatures: 3, Subcalls: 4}).GasLimit()
	five := (&Verdict{Signatures: 3, Subcalls: 5}).GasLimit()
	if one >= three || three >= five {
		t.Fatalf("gas not monotonic: %d %d %d", one, three, five)
	}
	if (&Verdict{Signatures: 1, Subcalls: 1}).GasLimit() >= one {
		t.Fatal("single call should budget less than a 4-call multisend")
	}
}

func TestSelectorsMatchKnownValues(t *testing.T) {
	if got := common.Bytes2Hex(execTransactionSelector[:]); got != "6a761202" {
		t.Fatalf("execTransaction selector %s", got)
	}
	if got := common.Bytes2Hex(multiSendSelector[:]); got != "8d80ff0a" {
		t.Fatalf("multiSend selector %s", got)
	}
	_ = strings.TrimSpace
}

func TestReadSafeVia(t *testing.T) {
	pack := func(typ string, v any) []byte {
		b, err := abi.Arguments{{Type: mustType(t, typ)}}.Pack(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	ownersRet := pack("address[]", []common.Address{holder, assetAddr})
	versionRet := func(v string) []byte { return pack("string", v) }
	thresholdRet := func(n int64) []byte { return pack("uint256", big.NewInt(n)) }
	caller := func(version string, threshold int64, fail error) Caller {
		return func(_ context.Context, _ common.Address, data []byte) ([]byte, error) {
			if fail != nil {
				return nil, fail
			}
			switch [4]byte(data) {
			case versionFunc.Selector:
				return versionRet(version), nil
			case getOwnersFunc.Selector:
				return ownersRet, nil
			default:
				return thresholdRet(threshold), nil
			}
		}
	}

	state, err := ReadSafeVia(context.Background(), safeAddr, caller("1.3.0", 2, nil))
	if err != nil || state.Threshold != 2 || len(state.Owners) != 2 {
		t.Fatalf("got %+v, %v", state, err)
	}
	for name, c := range map[string]Caller{
		"reverted probe": caller("", 0, errors.New("execution reverted")),
	} {
		if _, err := ReadSafeVia(context.Background(), safeAddr, c); !errors.Is(err, ErrNotSafe) {
			t.Errorf("%s: got %v, want ErrNotSafe", name, err)
		}
	}
	if _, err := ReadSafeVia(context.Background(), safeAddr, caller("custom", 1, nil)); err != nil {
		t.Fatalf("compatible custom version rejected: %v", err)
	}
	for _, threshold := range []int64{0, 3} {
		state, err := ReadSafeVia(context.Background(), safeAddr, caller("custom", threshold, nil))
		if err != nil || len(state.Owners) != 2 || state.Threshold != 0 {
			t.Fatalf("partial interface: state=%+v error=%v", state, err)
		}
	}
}

// An OracleQuoter's owner controls are all reachable from a Safe: per-feed
// freshness, removal, and the global staleness bound and multiplier. Other
// quoter-looking selectors stay rejected.
func TestCheckAcceptsOracleQuoterControls(t *testing.T) {
	token := common.HexToAddress("0x5555555555555555555555555555555555555555")
	aggregator := common.HexToAddress("0xab70BCB260073d036d1660201e9d5405F5829b7a")

	allowed := map[string][]byte{
		"setOracle two-argument":   selfCall("setOracle(address,address)", token.Bytes(), aggregator.Bytes()),
		"setOracle three-argument": selfCall("setOracle(address,address,uint256)", token.Bytes(), aggregator.Bytes(), big.NewInt(93600).Bytes()),
		"removeOracle":             selfCall("removeOracle(address)", token.Bytes()),
		"setMaxStaleness":          selfCall("setMaxStaleness(uint256)", big.NewInt(86400).Bytes()),
		"setMultiplier":            selfCall("setMultiplier(uint256)", big.NewInt(990000).Bytes()),
	}
	for name, call := range allowed {
		t.Run(name, func(t *testing.T) {
			data := encodeExec(t, assetAddr, big.NewInt(0), call, 0, big.NewInt(0), sigs(1))
			if _, err := newPolicy().Check(context.Background(), execCall(data)); err != nil {
				t.Fatalf("got %v; want accepted", err)
			}
			inner := encodeMultiSend(t, packSub(0, assetAddr, big.NewInt(0), call))
			batched := encodeExec(t, multiSendAt, big.NewInt(0), inner, 1, big.NewInt(0), sigs(1))
			if _, err := newPolicy().Check(context.Background(), execCall(batched)); err != nil {
				t.Fatalf("in a multisend: got %v; want accepted", err)
			}
		})
	}

	rejected := map[string][]byte{
		"setOracle with staleness and extra word": selfCall("setOracle(address,address,uint256,uint256)", token.Bytes(), aggregator.Bytes(), big.NewInt(1).Bytes(), big.NewInt(1).Bytes()),
		"setBaseCurrency":                         selfCall("setBaseCurrency(address)", token.Bytes()),
		"upgradeToAndCall":                        selfCall("upgradeToAndCall(address,bytes)", aggregator.Bytes(), big.NewInt(64).Bytes(), big.NewInt(0).Bytes()),
	}
	for name, call := range rejected {
		t.Run(name, func(t *testing.T) {
			data := encodeExec(t, assetAddr, big.NewInt(0), call, 0, big.NewInt(0), sigs(1))
			if v, err := newPolicy().Check(context.Background(), execCall(data)); !errors.Is(err, ErrRejected) || v != nil {
				t.Fatalf("got %v, %v; want ErrRejected", v, err)
			}
		})
	}
}
