package dagtest

import "testing"

// TestGenesisHash pins the genesis: another one changes the DAG of every test that uses a fixed seed.
func TestGenesisHash(t *testing.T) {
	params := MainnetParams()
	const expected = "47cd3d24eddf1add6612083a9d1e8fb0eabd2850efa7741c1c4b180207067d94"
	if got := params.GenesisHash.String(); got != expected {
		t.Errorf("the genesis is %s, want %s", got, expected)
	}
}
