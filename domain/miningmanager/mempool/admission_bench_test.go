package mempool

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/secp256k1"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/cloudflare/circl/sign/mldsa/mldsa44"
)

// admissionSigner signs input idx of tx, which spends an output paying to its script.
type admissionSigner struct {
	scriptPublicKey *externalapi.ScriptPublicKey
	sign            func(tx *externalapi.DomainTransaction, idx int) ([]byte, error)
}

func schnorrAdmissionSigner(b *testing.B, prefix util.Bech32Prefix) admissionSigner {
	keyPair, err := secp256k1.GenerateSchnorrKeyPair()
	if err != nil {
		b.Fatal(err)
	}
	publicKey, err := keyPair.SchnorrPublicKey()
	if err != nil {
		b.Fatal(err)
	}
	serialized, err := publicKey.Serialize()
	if err != nil {
		b.Fatal(err)
	}
	address, err := util.NewAddressPublicKey(serialized[:], prefix)
	if err != nil {
		b.Fatal(err)
	}
	scriptPublicKey, err := txscript.PayToAddrScript(address)
	if err != nil {
		b.Fatal(err)
	}
	return admissionSigner{scriptPublicKey, func(tx *externalapi.DomainTransaction, idx int) ([]byte, error) {
		return txscript.SignatureScript(tx, idx, consensushashing.SigHashAll, keyPair,
			&consensushashing.SighashReusedValues{})
	}}
}

func mldsa44AdmissionSigner(b *testing.B, prefix util.Bech32Prefix) admissionSigner {
	publicKey, privateKey, err := mldsa44.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	address, err := util.NewAddressPublicKeyHashMLDSA44(publicKey.Bytes(), prefix)
	if err != nil {
		b.Fatal(err)
	}
	scriptPublicKey, err := txscript.PayToAddrScript(address)
	if err != nil {
		b.Fatal(err)
	}
	return admissionSigner{scriptPublicKey, func(tx *externalapi.DomainTransaction, idx int) ([]byte, error) {
		return txscript.SignatureScriptMLDSA44(tx, idx, consensushashing.SigHashAll, privateKey,
			&consensushashing.SighashReusedValues{})
	}}
}

// signedAdmissionTransactions stages count*inputsPerTx outputs paying to signer into virtual and
// returns count signed transactions, each spending inputsPerTx of them.
func signedAdmissionTransactions(b *testing.B, stage func(*externalapi.DomainTransaction) error,
	signer admissionSigner, count, inputsPerTx int,
) []*externalapi.DomainTransaction {
	const outputValue = 100 * constants.SompiPerQuantumDAG
	const fee = constants.SompiPerQuantumDAG / 100

	funding := &externalapi.DomainTransaction{
		Version:      constants.MaxTransactionVersion,
		SubnetworkID: subnetworks.SubnetworkIDNative,
		Payload:      []byte{},
	}
	for range count * inputsPerTx {
		funding.Outputs = append(funding.Outputs,
			&externalapi.DomainTransactionOutput{Value: outputValue, ScriptPublicKey: signer.scriptPublicKey})
	}
	if err := stage(funding); err != nil {
		b.Fatal(err)
	}
	fundingID := consensushashing.TransactionID(funding)

	transactions := make([]*externalapi.DomainTransaction, count)
	for i := range transactions {
		tx := &externalapi.DomainTransaction{
			Version:      constants.MaxTransactionVersion,
			SubnetworkID: subnetworks.SubnetworkIDNative,
			Payload:      []byte{},
			Outputs: []*externalapi.DomainTransactionOutput{{
				Value: uint64(inputsPerTx)*outputValue - fee, ScriptPublicKey: signer.scriptPublicKey,
			}},
		}
		for j := range inputsPerTx {
			index := i*inputsPerTx + j
			tx.Inputs = append(tx.Inputs, &externalapi.DomainTransactionInput{
				PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *fundingID, Index: uint32(index)},
				Sequence:         constants.MaxTxInSequenceNum,
				SigOpCount:       1,
				UTXOEntry:        utxo.NewUTXOEntry(outputValue, signer.scriptPublicKey, false, 0),
			})
		}
		for j := range tx.Inputs {
			signatureScript, err := signer.sign(tx, j)
			if err != nil {
				b.Fatal(err)
			}
			tx.Inputs[j].SignatureScript = signatureScript
		}
		for _, input := range tx.Inputs {
			input.UTXOEntry = nil
		}
		transactions[i] = tx
	}
	return transactions
}

// BenchmarkValidateAndInsertTransaction measures mempool admission of signed transactions submitted
// from as many goroutines as GOMAXPROCS - the load many relaying peers and RPC clients put on it.
func BenchmarkValidateAndInsertTransaction(b *testing.B) {
	for _, bc := range []struct {
		name        string
		signer      func(*testing.B, util.Bech32Prefix) admissionSigner
		inputsPerTx int
	}{
		{"schnorr-1in", schnorrAdmissionSigner, 1},
		{"schnorr-10in", schnorrAdmissionSigner, 10},
		{"mldsa44-1in", mldsa44AdmissionSigner, 1},
		{"mldsa44-10in", mldsa44AdmissionSigner, 10},
	} {
		b.Run(bc.name, func(b *testing.B) {
			consensusConfig := &consensus.Config{Params: dagconfig.MainnetParams}
			consensusConfig.SkipProofOfWork = true
			tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "BenchmarkValidateAndInsertTransaction")
			if err != nil {
				b.Fatal(err)
			}
			defer teardown(false)
			tcAsConsensus := tc.(externalapi.Consensus)
			tcAsConsensusPointer := &tcAsConsensus
			config := configWithoutInputMinAge(tc.DAGParams())
			config.MaximumTransactionCount = uint64(b.N) + 1
			mp := New(config, consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)

			transactions := signedAdmissionTransactions(b, func(tx *externalapi.DomainTransaction) error {
				return testutils.StageCreatedOutputsToVirtual(tc, tx, 0)
			}, bc.signer(b, tc.DAGParams().Prefix), b.N, bc.inputsPerTx)

			var next atomic.Int64
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					tx := transactions[next.Add(1)-1]
					if _, err := mp.ValidateAndInsertTransaction(tx, false, false, false); err != nil {
						b.Error(err)
						return
					}
				}
			})
			b.StopTimer()
			if count := mp.TransactionCount(true, false); count != b.N {
				b.Fatalf("mempool holds %d transactions, want %d", count, b.N)
			}
		})
	}
}

// BenchmarkBlockCandidates measures what one block template build asks of a mempool holding 10,000
// ready one-input ML-DSA-44 transactions.
func BenchmarkBlockCandidates(b *testing.B) {
	const poolSize = 10_000
	consensusConfig := &consensus.Config{Params: dagconfig.MainnetParams}
	consensusConfig.SkipProofOfWork = true
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "BenchmarkBlockCandidates")
	if err != nil {
		b.Fatal(err)
	}
	defer teardown(false)
	tcAsConsensus := tc.(externalapi.Consensus)
	tcAsConsensusPointer := &tcAsConsensus
	mp := New(configWithoutInputMinAge(tc.DAGParams()), consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)
	transactions := signedAdmissionTransactions(b, func(tx *externalapi.DomainTransaction) error {
		return testutils.StageCreatedOutputsToVirtual(tc, tx, 0)
	}, mldsa44AdmissionSigner(b, tc.DAGParams().Prefix), poolSize, 1)
	for _, tx := range transactions {
		if _, err := mp.ValidateAndInsertTransaction(tx, false, false, false); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		candidates := mp.BlockCandidates()
		if len(candidates) != poolSize {
			b.Fatalf("%d candidates, want %d", len(candidates), poolSize)
		}
		// A block's worth, as transaction selection would pick.
		var selected []externalapi.DomainTransactionID
		mass := uint64(0)
		for _, candidate := range candidates {
			if mass+candidate.Mass > dagconfig.MainnetParams.MaxBlockMass {
				break
			}
			mass += candidate.Mass
			selected = append(selected, candidate.TransactionID)
		}
		if transactions := mp.TransactionsForBlockTemplate(selected); len(transactions) != len(selected) {
			b.Fatalf("%d transactions, want %d", len(transactions), len(selected))
		}
	}
}

// BenchmarkRevalidationAfterAdmission measures validating transactions through consensus again after
// the mempool admitted them, as block template building and block validation do: what the signature
// caches save once the pool holds more inputs than they do.
func BenchmarkRevalidationAfterAdmission(b *testing.B) {
	for _, poolSize := range []int{5_000, 20_000} {
		b.Run(fmt.Sprintf("schnorr-pool%d", poolSize), func(b *testing.B) {
			consensusConfig := &consensus.Config{Params: dagconfig.MainnetParams}
			consensusConfig.SkipProofOfWork = true
			tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "BenchmarkRevalidationAfterAdmission")
			if err != nil {
				b.Fatal(err)
			}
			defer teardown(false)
			tcAsConsensus := tc.(externalapi.Consensus)
			tcAsConsensusPointer := &tcAsConsensus
			mp := New(configWithoutInputMinAge(tc.DAGParams()), consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)
			transactions := signedAdmissionTransactions(b, func(tx *externalapi.DomainTransaction) error {
				return testutils.StageCreatedOutputsToVirtual(tc, tx, 0)
			}, schnorrAdmissionSigner(b, tc.DAGParams().Prefix), poolSize, 1)
			for _, tx := range transactions {
				if _, err := mp.ValidateAndInsertTransaction(tx, false, false, false); err != nil {
					b.Fatal(err)
				}
			}

			b.ResetTimer()
			for i := range b.N {
				tx := transactions[i%len(transactions)].Clone()
				for _, input := range tx.Inputs {
					input.UTXOEntry = nil
				}
				if err := tc.ValidateTransactionAndPopulateWithConsensusData(tx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkTransactionsByAddress measures what one GetMempoolEntriesByAddresses call asks of a mempool
// holding 10,000 one-input ML-DSA-44 transactions of another wallet: a wallet polling for its own
// pending spends.
func BenchmarkTransactionsByAddress(b *testing.B) {
	const poolSize = 10_000
	consensusConfig := &consensus.Config{Params: dagconfig.MainnetParams}
	consensusConfig.SkipProofOfWork = true
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "BenchmarkTransactionsByAddress")
	if err != nil {
		b.Fatal(err)
	}
	defer teardown(false)
	tcAsConsensus := tc.(externalapi.Consensus)
	tcAsConsensusPointer := &tcAsConsensus
	mp := New(configWithoutInputMinAge(tc.DAGParams()), consensusreference.NewConsensusReference(&tcAsConsensusPointer)).(*mempool)
	transactions := signedAdmissionTransactions(b, func(tx *externalapi.DomainTransaction) error {
		return testutils.StageCreatedOutputsToVirtual(tc, tx, 0)
	}, mldsa44AdmissionSigner(b, tc.DAGParams().Prefix), poolSize, 1)
	for _, tx := range transactions {
		if _, err := mp.ValidateAndInsertTransaction(tx, false, false, false); err != nil {
			b.Fatal(err)
		}
	}
	queried := schnorrAdmissionSigner(b, tc.DAGParams().Prefix).scriptPublicKey

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		inPool, inOrphans, err := mp.GetTransactionsByScriptPublicKeys(
			[]*externalapi.ScriptPublicKey{queried}, true, true)
		if err != nil {
			b.Fatal(err)
		}
		if len(inPool[0].Sending)+len(inPool[0].Receiving)+len(inOrphans[0].Sending)+len(inOrphans[0].Receiving) != 0 {
			b.Fatal("the queried address has transactions")
		}
	}
}
