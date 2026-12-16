package externalapi

// BlockWithTrustedData is a block with pre-filled data
// that is not validated by the consensus.
// This is used when bring the pruning point and its
// anticone on a pruned-headers node.
type BlockWithTrustedData struct {
	Block        *DomainBlock
	DAAWindow    []*TrustedDataDataDAAHeader
	GHOSTDAGData []*BlockGHOSTDAGDataHashPair
}

// TrustedDataDataDAAHeader is a block that belongs to BlockWithTrustedData.DAAWindow
type TrustedDataDataDAAHeader struct {
	Header       BlockHeader
	GHOSTDAGData *BlockGHOSTDAGData
}

// BlockGHOSTDAGDataHashPair is a pair of a block hash and its ghostdag data
type BlockGHOSTDAGDataHashPair struct {
	Hash         *DomainHash
	GHOSTDAGData *BlockGHOSTDAGData
	// DAAScore is the block's DAA score, the key the DAA window ranks blocks by. Only DAA window slices
	// (DAGTraversalManager.BlockWindowHeapSlice) set it; it is not serialized.
	DAAScore uint64
	// TimeInMilliseconds and Bits are the block's header timestamp and difficulty bits, which the
	// difficulty and past median time windows read for every block they hold. Like DAAScore, only DAA
	// window slices set them, and HasTimeAndBits says they are set; they are not serialized.
	TimeInMilliseconds int64
	Bits               uint32
	HasTimeAndBits     bool
}
