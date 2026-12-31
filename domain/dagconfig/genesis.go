// Copyright (c) 2014-2016 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package dagconfig

import (
	"math/big"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/muhash"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
)

var genesisTxOuts = []*externalapi.DomainTransactionOutput{}

var genesisTxPayload = []byte{
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // Blue score
	0x00, 0xE1, 0xF5, 0x05, 0x00, 0x00, 0x00, 0x00, // Subsidy
	0x00, 0x00, // script version
	0x01, // Varint
	0x00, // OP-FALSE
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x01, 0x46, 0xa1, 0x51, 0xf8, 0xa4, 0xe4,
	0x59, 0x1c, 0x45, 0xe8, 0x35, 0xdf, 0xca, 0x4a,
	0xc9, 0x9a, 0x73, 0x8a, 0x54, 0xa4, 0x5a, 0x65,
	0x51, 0x75, 0x61, 0x6e, 0x74, 0x75, 0x6d, 0x44,
	0x41, 0x47, 0x20, 0x69, 0x73, 0x20, 0x74, 0x68,
	0x65, 0x72, 0x65, 0x20, 0x66, 0x6f, 0x72, 0x20,
	0x79, 0x6f, 0x75, 0x2c, 0x20, 0x64, 0x65, 0x63,
	0x65, 0x6e, 0x74, 0x72, 0x61, 0x6c, 0x69, 0x7a,
	0x65, 0x64, 0x20, 0x6f, 0x70, 0x65, 0x6e, 0x20,
	0x6c, 0x6f, 0x77, 0x20, 0x65, 0x6e, 0x74, 0x72,
	0x79, 0x20, 0x63, 0x72, 0x79, 0x70, 0x74, 0x6f,
	0x20, 0x69, 0x6e, 0x20, 0x74, 0x68, 0x65, 0x20,
	0x77, 0x6f, 0x72, 0x6c, 0x64, 0x2c, 0x20, 0x79,
	0x6f, 0x75, 0x20, 0x61, 0x72, 0x65, 0x20, 0x74,
	0x68, 0x65, 0x72, 0x65, 0x20, 0x66, 0x6f, 0x72,
	0x20, 0x51, 0x75, 0x61, 0x6e, 0x74, 0x75, 0x6d,
	0x44, 0x41, 0x47, 0x2e,
}

// genesisCoinbaseTx is the coinbase transaction for the genesis blocks for
// the main network.
var genesisCoinbaseTx = transactionhelper.NewSubnetworkTransaction(0, []*externalapi.DomainTransactionInput{}, genesisTxOuts,
	&subnetworks.SubnetworkIDCoinbase, 0, genesisTxPayload)

// genesisHash is the hash of the first block in the block DAG for the main
// network (genesis block).
var genesisHash = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0xe5, 0x2d, 0x08, 0x0f, 0xb0, 0x6d, 0x8f, 0x83,
	0x65, 0xa6, 0x7c, 0xad, 0x71, 0x74, 0x9c, 0xec,
	0x05, 0x1b, 0x93, 0x8f, 0x65, 0x86, 0xdd, 0xbb,
	0x4c, 0x94, 0x74, 0x6b, 0xc5, 0x49, 0xcc, 0xbc,
})

// genesisMerkleRoot is the hash of the first transaction in the genesis block
// for the main network.
var genesisMerkleRoot = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0xa2, 0x86, 0x63, 0x71, 0xe0, 0x84, 0x06, 0xf8,
	0x1c, 0x05, 0x95, 0x39, 0x7c, 0xf8, 0xad, 0x72,
	0x3d, 0x2a, 0x23, 0x32, 0x56, 0x9a, 0x76, 0xdd,
	0xfc, 0xe1, 0xf0, 0xba, 0xda, 0x61, 0x4e, 0xda,
})

// genesisBlock defines the genesis block of the block DAG which serves as the
// public transaction ledger for the main network.
//
// Its time is mainnet's launch, 2027-01-08 19:27:40 UTC: no block on top of it is valid before. It is not final
// yet. The Bitcoin block hash in its payload is old, so the genesis is replaced shortly before the launch by one
// with a new hash, which nobody can have mined on in advance (docs/mainnet-launch.md).
var genesisBlock = externalapi.DomainBlock{
	Header: blockheader.NewImmutableBlockHeader(
		0,
		[]externalapi.BlockLevelParents{},
		genesisMerkleRoot,
		&externalapi.DomainHash{},
		externalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),
		1799436460000,
		0x1e7fffff,
		36597,
		0,
		0,
		big.NewInt(0),
		&externalapi.DomainHash{},
	),
	Transactions: []*externalapi.DomainTransaction{genesisCoinbaseTx},
}

var devnetGenesisTxOuts = []*externalapi.DomainTransactionOutput{}

var devnetGenesisTxPayload = []byte{
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // Blue score
	0x00, 0xE1, 0xF5, 0x05, 0x00, 0x00, 0x00, 0x00, // Subsidy
	0x00, 0x00, // Script version
	0x01,                                                                   // Varint
	0x00,                                                                   // OP-FALSE
	0x6b, 0x61, 0x73, 0x70, 0x61, 0x2d, 0x64, 0x65, 0x76, 0x6e, 0x65, 0x74, // kaspa-devnet
}

// devnetGenesisCoinbaseTx is the coinbase transaction for the genesis blocks for
// the development network.
var devnetGenesisCoinbaseTx = transactionhelper.NewSubnetworkTransaction(0,
	[]*externalapi.DomainTransactionInput{}, devnetGenesisTxOuts,
	&subnetworks.SubnetworkIDCoinbase, 0, devnetGenesisTxPayload)

// devGenesisHash is the hash of the first block in the block DAG for the development
// network (genesis block).
var devnetGenesisHash = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0x87, 0x77, 0xbe, 0x53, 0x06, 0x46, 0xc6, 0x45,
	0x38, 0x00, 0x79, 0x15, 0xed, 0xbb, 0x3e, 0x6f,
	0x96, 0x62, 0xdd, 0xa9, 0xc5, 0x41, 0xea, 0x8a,
	0xf0, 0x57, 0x6f, 0x84, 0x45, 0x15, 0x5d, 0x07,
})

// devnetGenesisMerkleRoot is the hash of the first transaction in the genesis block
// for the devopment network.
var devnetGenesisMerkleRoot = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0x81, 0xe5, 0x1e, 0xeb, 0x2f, 0xfd, 0xd9, 0x9a,
	0xc9, 0x52, 0x54, 0x20, 0xb5, 0x4f, 0xf2, 0xae,
	0x75, 0x3f, 0x21, 0x53, 0xfb, 0x28, 0xeb, 0xce,
	0x39, 0x7c, 0xec, 0x5d, 0x7b, 0xc3, 0x44, 0x9d,
})

// devnetGenesisBlock defines the genesis block of the block DAG which serves as the
// public transaction ledger for the development network.
var devnetGenesisBlock = externalapi.DomainBlock{
	Header: blockheader.NewImmutableBlockHeader(
		0,
		[]externalapi.BlockLevelParents{},
		devnetGenesisMerkleRoot,
		&externalapi.DomainHash{},
		externalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),
		0x11e9db49828,
		525264379,
		0x48e5e,
		0,
		0,
		big.NewInt(0),
		&externalapi.DomainHash{},
	),
	Transactions: []*externalapi.DomainTransaction{devnetGenesisCoinbaseTx},
}

var simnetGenesisTxOuts = []*externalapi.DomainTransactionOutput{}

var simnetGenesisTxPayload = []byte{
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // Blue score
	0x00, 0xE1, 0xF5, 0x05, 0x00, 0x00, 0x00, 0x00, // Subsidy
	0x00, 0x00, // Script version
	0x01,                                                                   // Varint
	0x00,                                                                   // OP-FALSE
	0x6b, 0x61, 0x73, 0x70, 0x61, 0x2d, 0x73, 0x69, 0x6d, 0x6e, 0x65, 0x74, // kaspa-simnet
}

// simnetGenesisCoinbaseTx is the coinbase transaction for the simnet genesis block.
var simnetGenesisCoinbaseTx = transactionhelper.NewSubnetworkTransaction(0,
	[]*externalapi.DomainTransactionInput{}, simnetGenesisTxOuts,
	&subnetworks.SubnetworkIDCoinbase, 0, simnetGenesisTxPayload)

// simnetGenesisHash is the hash of the first block in the block DAG for
// the simnet (genesis block).
var simnetGenesisHash = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0x67, 0x9a, 0xc6, 0x96, 0x4c, 0x23, 0x4a, 0x85, 0x36, 0x7b, 0x61, 0x19, 0xd7, 0x03, 0x2b, 0x58, 0xf6, 0x43, 0x56, 0xb5, 0x1a, 0x79, 0xd8, 0xfe, 0xcc, 0xe5, 0x61, 0x35, 0x82, 0xb7, 0x76, 0x86,
})

// simnetGenesisMerkleRoot is the hash of the first transaction in the genesis block
// for the devopment network.
var simnetGenesisMerkleRoot = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0x6a, 0xde, 0xef, 0x11, 0xf5, 0xf4, 0xb0, 0xcf, 0x6a, 0x64, 0x31, 0xca, 0x97, 0xb9, 0x70, 0xf4, 0xc1, 0xd7, 0x5a, 0x66, 0xb7, 0x93, 0xa0, 0x20, 0xff, 0x32, 0xef, 0x9b, 0xb7, 0x9b, 0x0e, 0x9d,
})

// simnetGenesisBlock defines the genesis block of the block DAG which serves as the
// public transaction ledger for the development network.
var simnetGenesisBlock = externalapi.DomainBlock{
	Header: blockheader.NewImmutableBlockHeader(
		0,
		[]externalapi.BlockLevelParents{},
		simnetGenesisMerkleRoot,
		&externalapi.DomainHash{},
		externalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),
		1709371763896,
		511705087,
		83330,
		0,
		0,
		big.NewInt(0),
		&externalapi.DomainHash{},
	),
	Transactions: []*externalapi.DomainTransaction{simnetGenesisCoinbaseTx},
}

var testnetGenesisTxOuts = []*externalapi.DomainTransactionOutput{}

var testnetGenesisTxPayload = []byte{
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // Blue score
	0x00, 0xE1, 0xF5, 0x05, 0x00, 0x00, 0x00, 0x00, // Subsidy
	0x00, 0x00, // Script version
	0x01, // Varint
	0x00, // OP-FALSE
	// quantumdag-testnet
	0x71, 0x75, 0x61, 0x6e, 0x74, 0x75, 0x6d, 0x64,
	0x61, 0x67, 0x2d, 0x74, 0x65, 0x73, 0x74, 0x6e,
	0x65, 0x74,
}

// testnetGenesisCoinbaseTx is the coinbase transaction for the testnet genesis block.
var testnetGenesisCoinbaseTx = transactionhelper.NewSubnetworkTransaction(0,
	[]*externalapi.DomainTransactionInput{}, testnetGenesisTxOuts,
	&subnetworks.SubnetworkIDCoinbase, 0, testnetGenesisTxPayload)

// testnetGenesisHash is the hash of the first block in the block DAG for the test
// network (genesis block).
var testnetGenesisHash = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0x7d, 0xee, 0xb4, 0x12, 0xbe, 0x6d, 0x47, 0xcb,
	0xde, 0x73, 0x73, 0x01, 0x9b, 0x09, 0xc8, 0xef,
	0x6c, 0xea, 0x01, 0x94, 0x6c, 0x0b, 0x2e, 0xf2,
	0x16, 0x68, 0xfa, 0x7c, 0x65, 0x04, 0x7c, 0x0f,
})

// testnetGenesisMerkleRoot is the hash of the first transaction in the genesis block
// for testnet.
var testnetGenesisMerkleRoot = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{
	0x35, 0x88, 0x4d, 0x52, 0xb6, 0x84, 0xd9, 0xd5,
	0xc7, 0xae, 0x3e, 0x49, 0xdb, 0x35, 0x18, 0xb8,
	0xda, 0xf6, 0xb3, 0x58, 0x75, 0x4e, 0xdc, 0x2d,
	0xb5, 0xb8, 0x92, 0x8b, 0xf8, 0xc6, 0xa8, 0x2b,
})

// testnetGenesisBlock defines the genesis block of the block DAG which serves as the
// public transaction ledger for testnet.
//
// It dates from 2026-12-31, when testnet was restarted because the difficulty window became 2,640 blocks instead
// of 5,280, so the difficulty of the blocks on its old chain is not what the consensus rules require.
var testnetGenesisBlock = externalapi.DomainBlock{
	Header: blockheader.NewImmutableBlockHeader(
		0,
		[]externalapi.BlockLevelParents{},
		testnetGenesisMerkleRoot,
		&externalapi.DomainHash{},
		externalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),
		1798727926000,
		0x1f0346dc,
		30890,
		0,
		0,
		big.NewInt(0),
		&externalapi.DomainHash{},
	),
	Transactions: []*externalapi.DomainTransaction{testnetGenesisCoinbaseTx},
}
