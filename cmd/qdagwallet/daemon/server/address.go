package server

import (
	"context"
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/pkg/errors"
)

// deriveChangeAddress resolves wallet change without reserving or tracking it. isMLDSA asks for the
// ML-DSA address of level, and level is ignored without it. The caller holds s.lock.
func (s *server) deriveChangeAddress(useExisting, isMLDSA bool, level mldsa.Level) (util.Address, *walletAddress, error) {
	if s.keysFile.IsImported() {
		return s.selectImportedWalletAddress(libqdagwallet.InternalKeychain)
	}

	var index uint32
	if !useExisting {
		var err error
		index, err = nextIndex(s.keysFile.LastUsedInternalIndex())
		if err != nil {
			return nil, nil, err
		}
	}
	walletAddr := &walletAddress{
		index:         index,
		cosignerIndex: s.walletAddressCosignerIndex(isMLDSA),
		keyChain:      libqdagwallet.InternalKeychain,
	}
	if isMLDSA {
		walletAddr.mldsa, walletAddr.mldsaLevel = true, level
		address, err := s.mldsaAddress(walletAddr)
		return address, walletAddr, err
	}

	address, err := libqdagwallet.Address(s.params, s.keysFile.ExtendedPublicKeys, s.keysFile.MinimumSignatures,
		s.walletAddressPath(walletAddr), s.keysFile.ECDSA)
	return address, walletAddr, err
}

type changeOutput struct {
	address    util.Address
	walletAddr *walletAddress
	fresh      bool
}

// commitChange tracks the change output and saves any new derivation index. Call it with
// s.lock held before the transaction can leave the daemon.
func (s *server) commitChange(change *changeOutput) error {
	if change == nil {
		return nil
	}
	if change.fresh && change.walletAddr.imported == nil {
		if err := s.keysFile.ReserveInternalIndex(change.walletAddr.index); err != nil {
			return err
		}
	}
	s.trackAddress(change.address.String(), change.walletAddr)
	return nil
}

// nextIndex uses the same effective last used index as the scan. A counter outside the scannable
// range is treated as unknown. A key chain that has reached the last scannable index is exhausted.
func nextIndex(lastUsedIndex uint32) (uint32, error) {
	index := scannableLastUsedIndex(lastUsedIndex) + 1
	if index >= scanIndexLimit {
		return 0, errors.New("wallet address index range exhausted")
	}
	return index, nil
}

// trackAddress adds an issued address to balance and UTXO queries so these reads
// can see incoming coins without waiting for discovery. The caller holds s.lock.
func (s *server) trackAddress(address string, walletAddr *walletAddress) {
	if s.addressSet == nil {
		s.addressSet = make(walletAddressSet)
	}
	s.addressSet[address] = walletAddr
}

// mldsaAddress returns the ML-DSA address at wAddr's index and key chain, from the key pool the
// wallet precomputed (see keys.MLDSAKeyPool).
func (s *server) mldsaAddress(wAddr *walletAddress) (util.Address, error) {
	if s.isMultisig() {
		redeemScript, err := s.mldsaMultiSigRedeemScript(wAddr)
		if err != nil {
			return nil, err
		}
		return libqdagwallet.MLDSAMultiSigAddress(s.params, redeemScript)
	}
	level := wAddr.mldsaLevel
	pool := s.keysFile.MLDSAKeyPool(level)
	publicKeyHash, ok := pool.PublicKeyHash(wAddr.keyChain, wAddr.index)
	if !ok {
		return nil, errors.Errorf("the wallet has %s keys for indexes below %d only, and index %d was requested; "+
			"stop the daemon and run `qdagwallet %s --count <n>` to generate more",
			level, pool.Size(), wAddr.index, generateKeysSubCmdName(level))
	}
	switch wAddr.mldsaForm {
	case libqdagwallet.MLDSAAddressFormP2PKH:
		return libqdagwallet.MLDSAAddress(level, s.params, publicKeyHash)
	case libqdagwallet.MLDSAAddressFormP2SH:
		return libqdagwallet.MLDSAScriptHashAddress(level, s.params, publicKeyHash)
	default:
		return nil, errors.Errorf("unknown ML-DSA address form %s", wAddr.mldsaForm)
	}
}

// generateKeysSubCmdName is the CLI command that fills the keys.MLDSAKeyPool of level; the daemon names
// it in errors but cannot run it, because it needs the password.
func generateKeysSubCmdName(level mldsa.Level) string {
	return fmt.Sprintf("generate-mldsa%d-keys", level.Number())
}

func importKeysSubCmdName(level mldsa.Level) string {
	return fmt.Sprintf("import-mldsa%d-keys", level.Number())
}

// mldsaMultiSigRedeemScript returns the ML-DSA multisig redeem script at wAddr's index and key
// chain, from every cosigner's key pool.
//
// Unlike the secp256k1 multisig addresses, these do not give each cosigner its own m/<cosigner>/...
// path space: that would need every cosigner's key pool for every other cosigner's space as well.
// The cost is that two cosigners' daemons can hand out the same address - address reuse, not a loss
// of funds.
func (s *server) mldsaMultiSigRedeemScript(wAddr *walletAddress) ([]byte, error) {
	if !libqdagwallet.SupportsMLDSAMultisig(len(s.keysFile.ExtendedPublicKeys), s.keysFile.MinimumSignatures) {
		return nil, errors.Errorf("ML-DSA multisig supports up to %d-of-%d, and this wallet is %d-of-%d",
			txscript.MaxMLDSAMultiSigSignatures, txscript.MaxMLDSAMultiSigKeys,
			s.keysFile.MinimumSignatures, len(s.keysFile.ExtendedPublicKeys))
	}
	level := wAddr.mldsaLevel
	cosignerPublicKeyHashes, err := s.keysFile.MLDSAMultiSigPublicKeyHashes(level, wAddr.keyChain, wAddr.index)
	if err != nil {
		return nil, errors.Wrapf(err, "stop the daemon, then import the missing keys with `qdagwallet %s` "+
			"or extend the pools with `qdagwallet %s`", importKeysSubCmdName(level), generateKeysSubCmdName(level))
	}
	return libqdagwallet.MLDSAMultiSigRedeemScript(level, cosignerPublicKeyHashes, s.keysFile.MinimumSignatures)
}

// walletAddressCosignerIndex returns the cosigner index of a new wallet address. ML-DSA multisig
// addresses share one address space across cosigners (see mldsaMultiSigRedeemScript), so they all
// use 0 - which is also what scanning assigns them, and walletAddress values are compared by value.
func (s *server) walletAddressCosignerIndex(isMLDSA bool) uint32 {
	if isMLDSA {
		return 0
	}
	return s.keysFile.CosignerIndex
}

// walletAddressRedeemScript returns the redeem script to carry in an unsigned transaction spending
// wAddr, or nil when the signers can rebuild it themselves - which is every case but ML-DSA P2SH,
// single-sig or multisig.
func (s *server) walletAddressRedeemScript(wAddr *walletAddress) ([]byte, error) {
	if !wAddr.mldsa {
		return nil, nil
	}
	if s.isMultisig() {
		return s.mldsaMultiSigRedeemScript(wAddr)
	}
	if wAddr.mldsaForm != libqdagwallet.MLDSAAddressFormP2SH {
		return nil, nil
	}
	publicKeyHash, ok := s.keysFile.MLDSAKeyPool(wAddr.mldsaLevel).PublicKeyHash(wAddr.keyChain, wAddr.index)
	if !ok {
		return nil, errors.Errorf("the wallet has no %s key at index %d", wAddr.mldsaLevel, wAddr.index)
	}
	return libqdagwallet.MLDSASingleSigRedeemScript(wAddr.mldsaLevel, publicKeyHash)
}

// checkMLDSAActivation refuses to hand out ML-DSA addresses before the network accepts ML-DSA
// spends: coins sent to one earlier would sit unspendable until the activation block version.
func (s *server) checkMLDSAActivation(virtualDAAScore uint64) error {
	if !libqdagwallet.MLDSAActive(s.params, virtualDAAScore) {
		return errors.Errorf("ML-DSA is not active on %s", s.params.Name)
	}
	return nil
}

func (s *server) ShowAddresses(ctx context.Context, request *pb.ShowAddressesRequest) (*pb.ShowAddressesResponse, error) {
	response, isMLDSA, err := s.snapshotShownAddresses(request)
	if err != nil {
		return nil, err
	}
	if isMLDSA && len(response.Address) != 0 {
		ctx, cancel := context.WithTimeout(ctx, s.addressListingTimeout)
		defer cancel()
		dagInfo, err := s.getBlockDAGInfo(ctx)
		if err != nil {
			return nil, err
		}
		if err := s.checkMLDSAActivation(dagInfo.VirtualDAAScore); err != nil {
			return nil, err
		}
	}
	return response, nil
}

func (s *server) snapshotShownAddresses(request *pb.ShowAddressesRequest) (*pb.ShowAddressesResponse, bool, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	if !s.isSynced() {
		return nil, false, errors.Errorf("wallet daemon is not synced yet, %s", s.formatSyncStateReport())
	}

	if s.keysFile.IsImported() {
		response, err := s.showImportedWalletAddresses(request)
		return response, false, err
	}

	// includeAll lists the three secp256k1 forms of each of a single-sig wallet's addresses - P2PK,
	// P2PKH and P2SH, in that order - and overrides the address type. ML-DSA addresses are not
	// among them: a caller that reads the answer three by three would take them for secp256k1
	// addresses of other indexes, and they are listed by asking for their address type.
	includeAll := request.GetIncludeAll() && !s.isMultisig()
	mldsaLevel, mldsaForm, mldsaRequested := mldsaAddressType(request.GetAddressType())
	mldsaRequested = mldsaRequested && !includeAll
	addresses := make([]string, 0)
	lastUsedExternalIndex := scannableLastUsedIndex(s.keysFile.LastUsedExternalIndex())
	for i := uint32(1); i <= lastUsedExternalIndex; i++ {
		walletAddr := &walletAddress{
			index:         i,
			cosignerIndex: s.keysFile.CosignerIndex,
			keyChain:      libqdagwallet.ExternalKeychain,
		}
		if includeAll {
			addressStrings, err := s.walletAddressStringsForScan(walletAddr)
			if err != nil {
				return nil, false, err
			}
			addresses = append(addresses, addressStrings...)
			continue
		}

		if mldsaRequested {
			for _, mldsaAddr := range s.mldsaWalletAddressesForScan(walletAddr) {
				if mldsaAddr.mldsaLevel != mldsaLevel || (mldsaAddr.mldsaForm != mldsaForm && !s.isMultisig()) {
					continue
				}
				address, err := s.mldsaAddress(mldsaAddr)
				if err != nil {
					return nil, false, err
				}
				addresses = append(addresses, address.String())
			}
			continue
		}

		path := s.walletAddressPath(walletAddr)
		// Default to P2PK for single-sig; multisig always returns P2SH.
		var singleSigType libqdagwallet.SingleSigAddressType
		switch request.GetAddressType() {
		case pb.AddressType_ADDRESS_TYPE_P2PK:
			singleSigType = libqdagwallet.SingleSigAddressTypeP2PK
		case pb.AddressType_ADDRESS_TYPE_P2PKH:
			singleSigType = libqdagwallet.SingleSigAddressTypeP2PKH
		case pb.AddressType_ADDRESS_TYPE_P2SH:
			singleSigType = libqdagwallet.SingleSigAddressTypeP2SH
		default:
			singleSigType = libqdagwallet.SingleSigAddressTypeP2PK
		}

		address, err := libqdagwallet.AddressWithSingleSigAddressType(s.params, s.keysFile.ExtendedPublicKeys, s.keysFile.MinimumSignatures, path, s.keysFile.ECDSA, singleSigType)
		if err != nil {
			return nil, false, err
		}
		addresses = append(addresses, address.String())
	}

	return &pb.ShowAddressesResponse{Address: addresses}, mldsaRequested, nil
}

func (s *server) NewAddress(ctx context.Context, request *pb.NewAddressRequest) (*pb.NewAddressResponse, error) {
	// Wait for the shared DAG-info route before taking s.lock, as GetBalance does, so other requests are
	// not held behind it. Activation does not end, so an answer fetched before the lock still holds.
	var dagInfo *appmessage.GetBlockDAGInfoResponseMessage
	var dagInfoErr error
	if _, _, ok := mldsaAddressType(request.GetAddressType()); ok {
		dagInfoCtx, cancel := context.WithTimeout(ctx, maxAddressListingRPCTimeout)
		defer cancel()
		dagInfo, dagInfoErr = s.getBlockDAGInfo(dagInfoCtx)
	}

	s.lock.Lock()
	defer s.lock.Unlock()

	if !s.isSynced() {
		return nil, errors.Errorf("wallet daemon is not synced yet, %s", s.formatSyncStateReport())
	}

	if level, form, ok := mldsaAddressType(request.GetAddressType()); ok {
		if s.keysFile.IsImported() {
			return nil, errors.Errorf("an imported wallet holds no %[1]s keys: create a new wallet in a new file with "+
				"`qdagwallet create --keys-file <new-file>`, then send the coins from this wallet to one of its %[1]s addresses", level)
		}
		if dagInfoErr != nil {
			return nil, dagInfoErr
		}
		if err := s.checkMLDSAActivation(dagInfo.VirtualDAAScore); err != nil {
			return nil, err
		}
		return s.newMLDSAAddress(level, form)
	}

	if s.keysFile.IsImported() {
		return s.importedWalletNewAddress(request)
	}

	index, err := nextIndex(s.keysFile.LastUsedExternalIndex())
	if err != nil {
		return nil, err
	}

	walletAddr := &walletAddress{
		index:         index,
		cosignerIndex: s.keysFile.CosignerIndex,
		keyChain:      libqdagwallet.ExternalKeychain,
	}
	response, err := s.deriveSecp256k1AddressResponse(s.walletAddressPath(walletAddr), request.GetAddressType())
	if err != nil {
		return nil, err
	}
	if err := s.keysFile.SetLastUsedExternalIndex(index); err != nil {
		return nil, err
	}
	if s.isMultisig() {
		s.trackAddress(response.Address, walletAddr)
	} else {
		s.trackAddress(response.P2PkAddress, walletAddr)
		s.trackAddress(response.P2PkhAddress, walletAddr)
		s.trackAddress(response.P2ShAddress, walletAddr)
	}
	return response, nil
}

func (s *server) deriveSecp256k1AddressResponse(path string, addressType pb.AddressType) (*pb.NewAddressResponse, error) {
	if s.isMultisig() {
		address, err := libqdagwallet.Address(s.params, s.keysFile.ExtendedPublicKeys, s.keysFile.MinimumSignatures, path, s.keysFile.ECDSA)
		if err != nil {
			return nil, err
		}
		return &pb.NewAddressResponse{Address: address.String()}, nil
	}

	addrP2PK, err := libqdagwallet.AddressWithSingleSigAddressType(s.params, s.keysFile.ExtendedPublicKeys, s.keysFile.MinimumSignatures, path, s.keysFile.ECDSA, libqdagwallet.SingleSigAddressTypeP2PK)
	if err != nil {
		return nil, err
	}

	addrP2PKH, err := libqdagwallet.AddressWithSingleSigAddressType(s.params, s.keysFile.ExtendedPublicKeys, s.keysFile.MinimumSignatures, path, s.keysFile.ECDSA, libqdagwallet.SingleSigAddressTypeP2PKH)
	if err != nil {
		return nil, err
	}

	addrP2SH, err := libqdagwallet.AddressWithSingleSigAddressType(s.params, s.keysFile.ExtendedPublicKeys, s.keysFile.MinimumSignatures, path, s.keysFile.ECDSA, libqdagwallet.SingleSigAddressTypeP2SH)
	if err != nil {
		return nil, err
	}

	var primary string
	switch addressType {
	case pb.AddressType_ADDRESS_TYPE_P2PK:
		primary = addrP2PK.String()
	case pb.AddressType_ADDRESS_TYPE_P2PKH:
		primary = addrP2PKH.String()
	case pb.AddressType_ADDRESS_TYPE_P2SH:
		primary = addrP2SH.String()
	default:
		primary = addrP2PK.String()
	}

	return &pb.NewAddressResponse{
		Address:      primary,
		P2PkAddress:  addrP2PK.String(),
		P2PkhAddress: addrP2PKH.String(),
		P2ShAddress:  addrP2SH.String(),
	}, nil
}

// mldsaAddressType returns the ML-DSA level and address form an address type asks for, and false when
// it is not an ML-DSA address type.
func mldsaAddressType(addressType pb.AddressType) (mldsa.Level, libqdagwallet.MLDSAAddressForm, bool) {
	switch addressType {
	case pb.AddressType_ADDRESS_TYPE_MLDSA44:
		return mldsa.Level44, libqdagwallet.MLDSAAddressFormP2PKH, true
	case pb.AddressType_ADDRESS_TYPE_MLDSA44_P2SH:
		return mldsa.Level44, libqdagwallet.MLDSAAddressFormP2SH, true
	case pb.AddressType_ADDRESS_TYPE_MLDSA65:
		return mldsa.Level65, libqdagwallet.MLDSAAddressFormP2PKH, true
	case pb.AddressType_ADDRESS_TYPE_MLDSA65_P2SH:
		return mldsa.Level65, libqdagwallet.MLDSAAddressFormP2SH, true
	case pb.AddressType_ADDRESS_TYPE_MLDSA87:
		return mldsa.Level87, libqdagwallet.MLDSAAddressFormP2PKH, true
	case pb.AddressType_ADDRESS_TYPE_MLDSA87_P2SH:
		return mldsa.Level87, libqdagwallet.MLDSAAddressFormP2SH, true
	default:
		return 0, 0, false
	}
}

// newMLDSAAddress hands out the ML-DSA address of level and form at the next external index. The caller
// checks network activation first. In a multisig wallet both forms name its multisig P2SH.
func (s *server) newMLDSAAddress(level mldsa.Level, form libqdagwallet.MLDSAAddressForm) (*pb.NewAddressResponse, error) {
	index, err := nextIndex(s.keysFile.LastUsedExternalIndex())
	if err != nil {
		return nil, err
	}

	walletAddr := &walletAddress{
		index:         index,
		cosignerIndex: s.walletAddressCosignerIndex(true),
		keyChain:      libqdagwallet.ExternalKeychain,
		mldsa:         true,
		mldsaLevel:    level,
	}
	if !s.isMultisig() {
		walletAddr.mldsaForm = form
	}
	// Resolve the address before consuming the index, so an exhausted key pool leaves the wallet as it was.
	address, err := s.mldsaAddress(walletAddr)
	if err != nil {
		return nil, err
	}

	if err := s.keysFile.SetLastUsedExternalIndex(index); err != nil {
		return nil, err
	}

	s.trackAddress(address.String(), walletAddr)
	return &pb.NewAddressResponse{Address: address.String()}, nil
}

// mldsaWalletAddressesForScan returns the ML-DSA counterparts of wAddr, of every level the wallet has
// something to query for: a multisig wallet's one multisig P2SH once every cosigner's keys of the level
// are imported, and a single-sig wallet's P2PKH and P2SH for the indexes the level's key pool covers.
func (s *server) mldsaWalletAddressesForScan(wAddr *walletAddress) []*walletAddress {
	var addresses []*walletAddress
	for _, level := range mldsa.Levels {
		mldsaAddr := *wAddr
		mldsaAddr.mldsa, mldsaAddr.mldsaLevel = true, level
		if s.isMultisig() {
			// One address space for all cosigners; see mldsaMultiSigRedeemScript.
			mldsaAddr.cosignerIndex = 0
			if _, err := s.mldsaMultiSigRedeemScript(&mldsaAddr); err == nil {
				addresses = append(addresses, &mldsaAddr)
			}
			continue
		}
		if _, ok := s.keysFile.MLDSAKeyPool(level).PublicKeyHash(wAddr.keyChain, wAddr.index); !ok {
			continue
		}
		for _, form := range []libqdagwallet.MLDSAAddressForm{libqdagwallet.MLDSAAddressFormP2PKH, libqdagwallet.MLDSAAddressFormP2SH} {
			formAddr := mldsaAddr
			formAddr.mldsaForm = form
			addresses = append(addresses, &formAddr)
		}
	}
	return addresses
}

// walletAddressStringsForScan returns all address encodings that should be queried
// for a given wallet derivation path.
//
// For single-sig wallets, this includes both legacy P2PK and modern P2PKH encodings
// so that upgrading the wallet does not "lose" old funds.
func (s *server) walletAddressStringsForScan(wAddr *walletAddress) ([]string, error) {
	addresses, err := libqdagwallet.WalletAddressesAtPath(s.params, s.keysFile.ExtendedPublicKeys,
		s.keysFile.MinimumSignatures, s.walletAddressPath(wAddr), s.keysFile.ECDSA)
	if err != nil {
		return nil, err
	}
	addressStrings := make([]string, len(addresses))
	for i, address := range addresses {
		addressStrings[i] = address.String()
	}
	return addressStrings, nil
}

func (s *server) walletAddressPath(wAddr *walletAddress) string {
	// ML-DSA multisig addresses share one m/<keychain>/<index> space (see mldsaMultiSigRedeemScript).
	return libqdagwallet.WalletAddressPath(s.isMultisig() && !wAddr.mldsa, wAddr.cosignerIndex, wAddr.keyChain, wAddr.index)
}

func (s *server) isMultisig() bool {
	return len(s.keysFile.ExtendedPublicKeys) > 1
}
