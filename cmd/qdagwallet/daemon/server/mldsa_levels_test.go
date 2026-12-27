package server

import (
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// newMLLevelsWallet is newMLWallet with keys of every ML-DSA level.
func newMLLevelsWallet(t *testing.T, n int, m uint32) *feeWallet {
	t.Helper()
	w := newMLWallet(t, n, m)
	for _, level := range mldsa.Levels {
		cosigners := make(map[string]*keys.MLDSAKeyPool, n)
		for i, mnemonic := range w.mnemonics {
			pool, err := keys.NewMLDSAKeyPool(level, mnemonic, 3, n > 1)
			if err != nil {
				t.Fatalf("NewMLDSAKeyPool: %+v", err)
			}
			cosigners[w.s.keysFile.ExtendedPublicKeys[i]] = pool
			if n == 1 {
				w.s.keysFile.SetMLDSAKeyPool(level, pool)
			}
		}
		if n > 1 {
			w.s.keysFile.SetMLDSACosigners(level, cosigners)
		}
	}
	w.s.indexCompoundP2SHAddresses()
	return w
}

func levelAddress(level mldsa.Level, keyChain uint8, index uint32) *walletAddress {
	return &walletAddress{index: index, keyChain: keyChain, mldsa: true, mldsaLevel: level}
}

// TestScanCoversEveryMLDSALevel pins that the scan asks for every address the wallet can issue.
func TestScanCoversEveryMLDSALevel(t *testing.T) {
	for _, tt := range []struct {
		cosigners, wantPerLevel int
	}{{1, 2}, {2, 1}} {
		w := newMLLevelsWallet(t, tt.cosigners, uint32(tt.cosigners))
		scanned, err := w.s.addressesToQuery(2, 3)
		if err != nil {
			t.Fatal(err)
		}
		count := make(map[mldsa.Level]int)
		for _, walletAddr := range scanned {
			if walletAddr.mldsa && walletAddr.keyChain == libqdagwallet.ExternalKeychain {
				count[walletAddr.mldsaLevel]++
			}
		}
		for _, level := range mldsa.Levels {
			if count[level] != tt.wantPerLevel {
				t.Errorf("%d cosigners: scanned %d %s receive addresses at one index, want %d",
					tt.cosigners, count[level], level, tt.wantPerLevel)
			}
		}
	}
}

// TestNewAddressOfEveryMLDSALevel pins the address type of each level and that its address is scanned.
func TestNewAddressOfEveryMLDSALevel(t *testing.T) {
	w := newMLLevelsWallet(t, 1, 1)
	scanned, err := w.s.addressesToQuery(0, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i, addressType := range []pb.AddressType{
		pb.AddressType_ADDRESS_TYPE_MLDSA44, pb.AddressType_ADDRESS_TYPE_MLDSA44_P2SH,
		pb.AddressType_ADDRESS_TYPE_MLDSA65, pb.AddressType_ADDRESS_TYPE_MLDSA65_P2SH,
		pb.AddressType_ADDRESS_TYPE_MLDSA87, pb.AddressType_ADDRESS_TYPE_MLDSA87_P2SH,
	} {
		wantLevel, wantP2SH := mldsa.Levels[i/2], i%2 == 1
		level, form, ok := mldsaAddressType(addressType)
		if !ok || level != wantLevel || (form == libqdagwallet.MLDSAAddressFormP2SH) != wantP2SH {
			t.Fatalf("%s is %s %s, %t", addressType, level, form, ok)
		}
		if err := w.s.keysFile.SetLastUsedExternalIndex(1); err != nil {
			t.Fatal(err)
		}
		response, err := w.s.newMLDSAAddress(level, form)
		if err != nil {
			t.Fatal(err)
		}
		found, ok := scanned[response.Address]
		if !ok || found.mldsaLevel != wantLevel || found.index != 2 {
			t.Fatalf("%s: issued %s, which the scan knows as %+v", addressType, response.Address, found)
		}
		decoded, err := util.DecodeAddress(response.Address, w.params.Prefix)
		if err != nil {
			t.Fatal(err)
		}
		if nativeLevel, native := libqdagwallet.MLDSAAddressLevel(decoded); native == wantP2SH || (native && nativeLevel != wantLevel) {
			t.Fatalf("%s: issued a %T", addressType, decoded)
		}
	}
}

// TestSendKeepsTheHighestMLDSALevel pins that change goes to the highest level among the coins spent, and
// that the mass estimated before signing is the signed transaction's.
func TestSendKeepsTheHighestMLDSALevel(t *testing.T) {
	for _, cosigners := range []int{1, 2} {
		for _, level := range mldsa.Levels {
			t.Run(fmt.Sprintf("%s with %d signers", level, cosigners), func(t *testing.T) {
				w := newMLLevelsWallet(t, cosigners, uint32(cosigners))
				w.fund(t,
					coinSpec{levelAddress(mldsa.Level44, libqdagwallet.ExternalKeychain, 1), 300_000_000},
					coinSpec{levelAddress(level, libqdagwallet.ExternalKeychain, 2), 500_000_000})
				destination := w.address(t, levelAddress(mldsa.Level44, libqdagwallet.ExternalKeychain, 1))
				transactions, err := w.send(destination, 600_000_000, false, nil, false, nil)
				sent := parseSent(t, w, transactions, err)
				want := w.address(t, levelAddress(level, libqdagwallet.InternalKeychain, 1)).String()
				if len(sent.outputs) != 2 || sent.outputs[1] != want {
					t.Fatalf("the outputs are %v, want change to %s", sent.outputs, want)
				}
				estimated, err := w.s.requireStandardMass(transactions[0])
				if err != nil {
					t.Fatal(err)
				}
				mass, err := w.s.estimateMassAfterSignatures(estimated)
				if err != nil {
					t.Fatal(err)
				}
				signed, err := libqdagwallet.Sign(w.params, w.mnemonics, transactions[0], false)
				if err != nil {
					t.Fatal(err)
				}
				tx, err := libqdagwallet.ExtractTransaction(signed, false)
				if err != nil {
					t.Fatal(err)
				}
				if got := w.s.txMassCalculator.CalculateTransactionMass(tx); got != mass {
					t.Fatalf("estimated a mass of %d, the signed transaction has %d", mass, got)
				}
			})
		}
	}
}

// TestCompoundDoesNotWeakenCoins pins that a compound leaves out coins of a higher level than its
// destination, native or P2SH, unless the user named their addresses.
func TestCompoundDoesNotWeakenCoins(t *testing.T) {
	w := newMLLevelsWallet(t, 1, 1)
	var coins []coinSpec
	for _, level := range mldsa.Levels {
		walletAddr := levelAddress(level, libqdagwallet.ExternalKeychain, 1)
		coins = append(coins, coinSpec{walletAddr, 50_000_000}, coinSpec{walletAddr, 60_000_000})
	}
	w.fund(t, coins...)
	for _, level := range mldsa.Levels {
		for _, form := range []libqdagwallet.MLDSAAddressForm{libqdagwallet.MLDSAAddressFormP2PKH, libqdagwallet.MLDSAAddressFormP2SH} {
			walletAddr := levelAddress(level, libqdagwallet.ExternalKeychain, 2)
			walletAddr.mldsaForm = form
			destination := w.address(t, walletAddr)
			selected, skipped, err := w.s.selectUTXOsForCompoundingAt(feeTestVirtualDAAScore, nil, destination, nil)
			if err != nil {
				t.Fatal(err)
			}
			wantSelected := 2 * (int(level) + 1)
			if len(selected) != wantSelected || skipped != len(coins)-wantSelected {
				t.Errorf("to an %s %s address: took %d coins and left out %d, want %d and %d",
					level, form, len(selected), skipped, wantSelected, len(coins)-wantSelected)
			}
			if highest, _ := highestMLDSALevel(selected); highest != level {
				t.Errorf("to an %s address: took coins up to %s", level, highest)
			}
		}
	}
	strongest := levelAddress(mldsa.Level87, libqdagwallet.ExternalKeychain, 1)
	selected, _, err := w.s.selectUTXOsForCompoundingAt(feeTestVirtualDAAScore, []*walletAddress{strongest},
		w.address(t, levelAddress(mldsa.Level44, libqdagwallet.ExternalKeychain, 2)), nil)
	if err != nil || len(selected) != 2 {
		t.Fatalf("named addresses: took %d coins, %v", len(selected), err)
	}
}

// TestScanGapOfEachMLDSALevel pins that a level's gap names that level and its commands, and that a wallet
// that never had keys of a stronger level is not told about it.
func TestScanGapOfEachMLDSALevel(t *testing.T) {
	w := newMLWallet(t, 1, 1)
	if err := w.s.keysFile.SetLastUsedExternalIndex(9); err != nil {
		t.Fatal(err)
	}
	if gap, _ := w.s.mldsaScanGap(mldsa.Level65); gap != "" {
		t.Fatalf("a wallet without ML-DSA-65 keys reports a gap: %s", gap)
	}
	w = newMLLevelsWallet(t, 1, 1)
	if err := w.s.keysFile.SetLastUsedExternalIndex(9); err != nil {
		t.Fatal(err)
	}
	gap, _ := w.s.mldsaScanGap(mldsa.Level87)
	want := "receive ML-DSA-87 addresses from index 3 on are not scanned (last used receive index 9). Coins there are missed " +
		"if those addresses were used. Recovery needs a known highest index or longer pools from backup."
	if gap != want {
		t.Fatalf("got %q, want %q", gap, want)
	}
}
